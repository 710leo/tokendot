package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func testFilters(t *testing.T, s *Store) []Filter {
	ps, err := s.Projects(context.Background())
	if err != nil || len(ps) != 3 {
		t.Fatalf("projects = %+v %v", ps, err)
	}
	return []Filter{
		{},
		{Agent: model.AgentClaudeCode},
		{Agent: model.AgentCodex},
		{Origin: string(model.OriginHuman)},
		{Origin: string(model.OriginSubagent)},
		{Model: "m1"},
		{ProjectID: ps[0].ID},
		{Agent: model.AgentClaudeCode, ProjectID: ps[1].ID, Origin: string(model.OriginAutomation)},
	}
}

func withRange(f Filter, from, to int64) Filter {
	f.From, f.To = from, to
	return f
}

func TestSummaryAndTable(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	ranges := [][2]int64{
		{genStart + 72*hourMS, genStart + 120*hourMS},                        // hour-aligned: rollups
		{genStart + 72*hourMS + 17*minute, genStart + 120*hourMS - 3*minute}, // direct
	}
	for _, f := range testFilters(t, s) {
		for _, r := range ranges {
			f := withRange(f, r[0], r[1])
			sum, err := s.Summary(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			want := d.totals(f, "")[""]
			if !sameTotals(sum.Current, *want) {
				t.Fatalf("summary %+v current\n got %s\nwant %s", f, fmtTotals(sum.Current), fmtTotals(*want))
			}
			pf := withRange(f, 2*f.From-f.To, f.From)
			if wantPrev := d.totals(pf, "")[""]; !sameTotals(sum.Previous, *wantPrev) {
				t.Fatalf("summary %+v previous\n got %s\nwant %s", f, fmtTotals(sum.Previous), fmtTotals(*wantPrev))
			}
			if sum.From != f.From || sum.To != f.To {
				t.Fatalf("summary range %d..%d", sum.From, sum.To)
			}
			if useRollup(f) {
				direct, err := s.summary(ctx, f, false)
				if err != nil {
					t.Fatal(err)
				}
				if !sameTotals(direct.Current, sum.Current) || !sameTotals(direct.Previous, sum.Previous) {
					t.Fatalf("summary %+v: rollup and direct differ", f)
				}
			}
			if f.Agent == model.AgentCodex && (sum.Current.APIErrors != nil || sum.Previous.APIErrors != nil) {
				t.Fatal("codex-only summary has api_errors")
			}

			for _, g := range []string{GroupModel, GroupAgent, GroupProject, GroupOrigin, GroupKind} {
				rows, err := s.Table(ctx, TableQuery{Filter: f, Group: g})
				if err != nil {
					t.Fatal(err)
				}
				want := d.totals(f, g)
				if len(rows) != len(want) {
					t.Fatalf("table %s %+v: %d rows, want %d", g, f, len(rows), len(want))
				}
				for i, row := range rows {
					w := want[row.Key]
					if w == nil || !sameTotals(row.Totals, *w) {
						t.Fatalf("table %s %+v row %s\n got %s\nwant %v", g, f, row.Key, fmtTotals(row.Totals), w)
					}
					if i > 0 && rows[i-1].CostUSD < row.CostUSD {
						t.Fatalf("table %s not ordered by cost", g)
					}
					if g == GroupAgent && row.Key == model.AgentCodex && (row.Name != "Codex" || row.APIErrors != nil) {
						t.Fatalf("codex row = %+v", row)
					}
					if g == GroupProject && row.Key != "0" && row.Name == "" {
						t.Fatalf("project row without name: %+v", row)
					}
				}
				if useRollup(f) {
					direct, err := s.table(ctx, scope{Filter: f}, g, false)
					if err != nil {
						t.Fatal(err)
					}
					if len(direct) != len(rows) {
						t.Fatalf("table %s: rollup and direct differ in length", g)
					}
					for i := range rows {
						if direct[i].Key != rows[i].Key || !sameTotals(direct[i].Totals, rows[i].Totals) {
							t.Fatalf("table %s: rollup and direct differ at %d", g, i)
						}
					}
				}
			}
		}
	}
	// Open-ended filters: everything, and no previous period.
	sum, err := s.Summary(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if !sameTotals(sum.Current, *d.totals(Filter{}, "")[""]) || sum.Previous.Requests != 0 || sum.Previous.APIErrors == nil {
		t.Fatalf("open summary = %+v", sum)
	}
	if _, err := s.Summary(ctx, Filter{From: 10, To: 5}); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("reversed range: %v", err)
	}
	if _, err := s.Table(ctx, TableQuery{Group: "nope"}); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("bad group: %v", err)
	}
}

func TestSeriesAgainstOracle(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	measures := []string{MeasureCost, MeasureTokens, MeasureRequests, MeasureErrors, MeasureAPIErrors,
		MeasureToolFailures, MeasureTurnP50, MeasureTTFTP50}
	groups := []string{GroupModel, GroupAgent, GroupProject, GroupOrigin, GroupKind}
	type bz struct{ bucket, tz string }
	bzs := []bz{{BucketHour, ""}, {BucketHour, "Asia/Shanghai"}, {BucketHour, "America/New_York"}, {BucketDay, ""}, {BucketDay, "Asia/Shanghai"}, {BucketDay, "America/New_York"},
		{BucketWeek, ""}, {BucketWeek, "Asia/Shanghai"}, {BucketWeek, "America/New_York"}}
	ranges := [][2]int64{
		{genStart, genEnd},
		{genStart + 5*hourMS + 7*minute, genEnd - 2*hourMS - 11*minute},
		{genStart, genEnd + 3*24*hourMS}, // trailing days with no data
	}
	run := func(q SeriesQuery) {
		t.Helper()
		loc := time.UTC
		if q.TZ != "" {
			loc = mustLoc(t, q.TZ)
		}
		label := q.Measure + "/" + q.Group + "/" + q.Bucket + "/" + q.TZ + "/" + q.TokenType
		got, err := s.Series(ctx, q)
		if (q.Measure == MeasureTurnP50 || q.Measure == MeasureTTFTP50) && q.Group == GroupKind {
			if !errors.Is(err, ErrBadQuery) {
				t.Fatalf("%s: want ErrBadQuery, got %v", label, err)
			}
			return
		}
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if got.Unit != measureUnits[q.Measure] {
			t.Fatalf("%s: unit %s", label, got.Unit)
		}
		checkSeries(t, label, got, d.series(q, loc), q, loc)
		if useRollup(q.Filter) {
			direct, err := s.series(ctx, q, false)
			if err != nil {
				t.Fatal(err)
			}
			if !sameSeries(got, direct) {
				t.Fatalf("%s: rollup and direct differ", label)
			}
		}
	}
	for _, r := range ranges {
		for _, m := range measures {
			for _, g := range groups {
				for _, b := range bzs {
					run(SeriesQuery{Filter: Filter{From: r[0], To: r[1]}, Measure: m, Group: g, Bucket: b.bucket, TZ: b.tz})
				}
			}
		}
	}
	for _, f := range testFilters(t, s) {
		for _, m := range measures {
			run(SeriesQuery{Filter: withRange(f, genStart, genEnd), Measure: m, Group: GroupModel, Bucket: BucketDay, TZ: "America/New_York"})
		}
	}
	for _, tt := range []string{TokenInput, TokenOutput, TokenCacheRead, TokenCacheWrite} {
		for _, g := range groups {
			run(SeriesQuery{Filter: Filter{From: genStart, To: genEnd}, Measure: MeasureTokens, Group: g, Bucket: BucketDay, TokenType: tt})
		}
	}

	// The fold: ten Claude models plus two Codex ones and "subonly".
	got, err := s.Series(ctx, SeriesQuery{Filter: Filter{From: genStart, To: genEnd}, Measure: MeasureTokens, Group: GroupModel, Bucket: BucketDay})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Series) != MaxSeries+1 || got.Series[MaxSeries].Key != "other" || len(got.Other) != 13-MaxSeries {
		t.Fatalf("fold: %d items, other %v", len(got.Series), got.Other)
	}
	for i := 1; i < MaxSeries; i++ {
		if total(got.Series[i]) > total(got.Series[i-1]) {
			t.Fatal("series not ordered by total")
		}
	}
	// Codex-only api_errors has nothing to show.
	got, err = s.Series(ctx, SeriesQuery{Filter: Filter{From: genStart, To: genEnd, Agent: "codex"}, Measure: MeasureAPIErrors, Group: GroupModel, Bucket: BucketDay})
	if err != nil || len(got.Series) != 0 || len(got.Buckets) != 8 {
		t.Fatalf("codex api_errors = %+v %v", got, err)
	}
	// Names.
	got, _ = s.Series(ctx, SeriesQuery{Filter: Filter{From: genStart, To: genEnd}, Measure: MeasureRequests, Group: GroupAgent, Bucket: BucketDay})
	names := map[string]string{}
	for _, it := range got.Series {
		names[it.Key] = it.Name
	}
	if names["claude-code"] != "Claude Code" || names["codex"] != "Codex" {
		t.Fatalf("agent names = %v", names)
	}
}

func total(it SeriesItem) float64 {
	var s float64
	for _, v := range it.Values {
		if v != nil {
			s += *v
		}
	}
	return s
}

func TestSeriesErrorsAndBuckets(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	q := SeriesQuery{Filter: Filter{From: base, To: base + 24*hourMS}, Measure: MeasureCost, Group: GroupModel, Bucket: BucketDay}
	bad := []func(q *SeriesQuery){
		func(q *SeriesQuery) { q.Measure = "nope" },
		func(q *SeriesQuery) { q.Group = "nope" },
		func(q *SeriesQuery) { q.Group = "" },
		func(q *SeriesQuery) { q.Bucket = "month" },
		func(q *SeriesQuery) { q.TokenType = "nope" },
		func(q *SeriesQuery) { q.TZ = "Mars/Olympus" },
		func(q *SeriesQuery) { q.To = q.From },
		func(q *SeriesQuery) { q.From = 0 },
		func(q *SeriesQuery) { q.Bucket = BucketHour; q.To = q.From + 30*366*24*hourMS },
	}
	for i, mod := range bad {
		qq := q
		mod(&qq)
		if _, err := s.Series(ctx, qq); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("case %d: %v", i, err)
		}
	}
	if _, err := s.Today(ctx, TodayQuery{Now: base, TZ: "Nowhere/Zone"}); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("today bad tz: %v", err)
	}

	// Day buckets across the US daylight-saving change (2026-03-08): local
	// midnights are 24 h apart except the 23-hour day of the change.
	ny := mustLoc(t, "America/New_York")
	from := time.Date(2026, 3, 7, 12, 0, 0, 0, ny).UnixMilli()
	to := time.Date(2026, 3, 10, 0, 0, 0, 0, ny).UnixMilli()
	got, err := s.Series(ctx, SeriesQuery{Filter: Filter{From: from, To: to}, Measure: MeasureCost, Group: GroupModel, Bucket: BucketDay, TZ: "America/New_York"})
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{
		time.Date(2026, 3, 7, 5, 0, 0, 0, time.UTC).UnixMilli(),
		time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC).UnixMilli(),
		time.Date(2026, 3, 9, 4, 0, 0, 0, time.UTC).UnixMilli(),
	}
	if !slices.Equal(got.Buckets, want) {
		t.Fatalf("NY day buckets = %v, want %v", got.Buckets, want)
	}
	// Week buckets start on local Monday midnight; Shanghai is UTC+8.
	got, _ = s.Series(ctx, SeriesQuery{Filter: Filter{From: base, To: base + 8*24*hourMS}, Measure: MeasureCost, Group: GroupModel, Bucket: BucketWeek, TZ: "Asia/Shanghai"})
	want = []int64{
		time.Date(2026, 3, 1, 16, 0, 0, 0, time.UTC).UnixMilli(),
		time.Date(2026, 3, 8, 16, 0, 0, 0, time.UTC).UnixMilli(),
	}
	if !slices.Equal(got.Buckets, want) {
		t.Fatalf("Shanghai week buckets = %v, want %v", got.Buckets, want)
	}
	// Week buckets across the DST change: 167 hours.
	got, _ = s.Series(ctx, SeriesQuery{Filter: Filter{From: from, To: from + 14*24*hourMS}, Measure: MeasureCost, Group: GroupModel, Bucket: BucketWeek, TZ: "America/New_York"})
	if len(got.Buckets) != 3 || got.Buckets[1]-got.Buckets[0] != 167*hourMS || got.Buckets[2]-got.Buckets[1] != 168*hourMS {
		t.Fatalf("NY week buckets = %v", got.Buckets)
	}
}

func TestMedians(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	const sid = "codex:m"
	b := Batch{Sessions: []model.Session{sess(sid, "", "", "/m.jsonl", base, base)}}
	turn := func(id string, start, dur int64, ttft *int64) model.Turn {
		return model.Turn{ID: id, SessionID: sid, Agent: "codex", StartedAt: start, DurationMS: i64(dur), TTFTMS: ttft,
			Model: "gpt", Origin: model.OriginHuman, Ended: model.TurnCompleted}
	}
	// Hour 0: three turns (odd). Hour 1: four turns (even, 250.5 rounds down).
	// Hour 2: one open turn only. Hour 3: nothing.
	b.Turns = []model.Turn{
		turn("t1", base+1*minute, 100, i64(10)), turn("t2", base+2*minute, 300, i64(30)), turn("t3", base+3*minute, 200, nil),
		turn("t4", base+hourMS, 100, nil), turn("t5", base+hourMS+1, 200, nil), turn("t6", base+hourMS+2, 301, nil), turn("t7", base+hourMS+3, 1000, nil),
		{ID: "t8", SessionID: sid, Agent: "codex", StartedAt: base + 2*hourMS, Origin: model.OriginHuman, Ended: model.TurnOpen},
	}
	applyOK(t, s, b)
	q := SeriesQuery{Filter: Filter{From: base, To: base + 4*hourMS}, Measure: MeasureTurnP50, Group: GroupModel, Bucket: BucketHour}
	got, err := s.Series(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Series) != 1 {
		t.Fatalf("series = %+v", got)
	}
	v := got.Series[0].Values
	if *v[0] != 200 || *v[1] != 250 || v[2] != nil || v[3] != nil {
		t.Fatalf("medians = %v %v %v %v", deref(v[0]), deref(v[1]), deref(v[2]), deref(v[3]))
	}
	q.Measure = MeasureTTFTP50
	got, _ = s.Series(ctx, q)
	if v := got.Series[0].Values; *v[0] != 20 || v[1] != nil {
		t.Fatalf("ttft medians = %v %v", deref(v[0]), deref(v[1]))
	}
	sum, _ := s.Summary(ctx, Filter{From: base, To: base + hourMS})
	if *sum.Current.TurnP50MS != 200 || *sum.Current.TTFTP50MS != 20 || sum.Current.Turns != 3 || sum.Current.APIErrors == nil {
		t.Fatalf("summary hour 0 = %s", fmtTotals(sum.Current))
	}
	sum, _ = s.Summary(ctx, Filter{From: base + 2*hourMS, To: base + 4*hourMS})
	if sum.Current.TurnP50MS != nil || sum.Current.TTFTP50MS != nil || sum.Current.Turns != 0 {
		t.Fatalf("summary without finished turns = %s", fmtTotals(sum.Current))
	}
	sum, _ = s.Summary(ctx, Filter{From: base, To: base + 4*hourMS, Agent: "claude-code"})
	if sum.Current.TTFTP50MS != nil {
		t.Fatal("claude-code scope reports ttft")
	}
}

func TestSessionsPaging(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)

	type agg struct {
		tokens, turns, errorTurns, subagents, errors, interrupts, compacts, active int64
		cost                                                                       float64
		models                                                                     map[string]float64
	}
	owner := func(sid string) string {
		if p := d.sessions[sid].ParentID; p != "" {
			return p
		}
		return sid
	}
	aggs := map[string]*agg{}
	get := func(id string) *agg {
		if aggs[id] == nil {
			aggs[id] = &agg{models: map[string]float64{}}
		}
		return aggs[id]
	}
	for _, ss := range d.sessions {
		if ss.ParentID != "" {
			get(ss.ParentID).subagents++
		}
	}
	for _, r := range d.reqs {
		a := get(owner(r.SessionID))
		a.tokens += r.InputTokens + r.OutputTokens + r.CacheReadTokens + r.CacheWriteTokens
		if r.CostUSD != nil {
			a.cost += *r.CostUSD
			a.models[r.Model] += *r.CostUSD
		} else {
			a.models[r.Model] += 0
		}
		if r.ErrorType != "" {
			a.errors++
		}
	}
	errTurns := map[string]map[string]bool{}
	for _, r := range d.reqs {
		if r.ErrorType != "" && r.TurnID != "" && d.sessions[r.SessionID].ParentID == "" {
			if errTurns[r.SessionID] == nil {
				errTurns[r.SessionID] = map[string]bool{}
			}
			errTurns[r.SessionID][r.TurnID] = true
		}
	}
	if len(errTurns) == 0 {
		t.Fatal("generated data has no top-level turn with an API error")
	}
	for sid, m := range errTurns {
		get(sid).errorTurns = int64(len(m))
	}
	for _, tn := range d.turns {
		a := get(owner(tn.SessionID))
		if owner(tn.SessionID) == tn.SessionID {
			a.turns++
		}
		if tn.DurationMS != nil {
			a.active += *tn.DurationMS
		}
	}
	for _, c := range d.tools {
		if c.OK != nil && !*c.OK {
			get(owner(c.SessionID)).errors++
		}
	}
	for _, e := range d.events {
		switch e.Kind {
		case model.EventInterrupt:
			get(owner(e.SessionID)).interrupts++
		case model.EventCompaction:
			get(owner(e.SessionID)).compacts++
		}
	}

	collectQ := func(q SessionQuery, limit int) []SessionRow {
		var out []SessionRow
		cursor := ""
		for pages := 0; ; pages++ {
			q.Limit, q.Cursor = limit, cursor
			page, err := s.Sessions(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Items) > max(limit, 1) || pages > 100 {
				t.Fatalf("page of %d items", len(page.Items))
			}
			out = append(out, page.Items...)
			if page.NextCursor == "" {
				return out
			}
			cursor = page.NextCursor
		}
	}
	collect := func(f Filter, limit int) []SessionRow { return collectQ(SessionQuery{Filter: f}, limit) }
	expect := func(f Filter, pred func(model.Session) bool) []string {
		var ids []model.Session
		for _, ss := range d.sessions {
			if ss.ParentID == "" && inRange(f, ss.StartedAt) && pred(ss) {
				ids = append(ids, ss)
			}
		}
		slices.SortFunc(ids, func(a, b model.Session) int {
			if a.StartedAt != b.StartedAt {
				return int(b.StartedAt - a.StartedAt)
			}
			if a.ID > b.ID {
				return -1
			}
			return 1
		})
		var out []string
		for _, ss := range ids {
			out = append(out, ss.ID)
		}
		return out
	}
	idsOf := func(rows []SessionRow) []string {
		var out []string
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}

	want := expect(Filter{}, func(model.Session) bool { return true })
	ties := 0
	for i := 1; i < len(want); i++ {
		if d.sessions[want[i]].StartedAt == d.sessions[want[i-1]].StartedAt {
			ties++
		}
	}
	if ties < 2 {
		t.Fatalf("dataset has %d start-time ties; cursor ties untested", ties)
	}
	var all []SessionRow
	for _, limit := range []int{1, 2, 3, 7} {
		all = collect(Filter{}, limit)
		if !slices.Equal(idsOf(all), want) {
			t.Fatalf("paged ids (limit %d)\n got %v\nwant %v", limit, idsOf(all), want)
		}
	}
	for _, r := range all {
		a := get(r.ID)
		best, bestCost := "", -1.0
		for m, c := range a.models {
			if c > bestCost || (c == bestCost && m < best) {
				best, bestCost = m, c
			}
		}
		if r.Tokens != a.tokens || !near(r.CostUSD, a.cost) || r.Turns != a.turns || r.ErrorTurns != a.errorTurns || r.Subagents != a.subagents ||
			r.Errors != a.errors || r.Interrupts != a.interrupts || r.Compacts != a.compacts || r.ActiveMS != a.active ||
			(len(a.models) > 0 && r.Model != best) {
			t.Fatalf("session %s = %+v\nwant %+v model %s", r.ID, r, *a, best)
		}
		ss := d.sessions[r.ID]
		if r.Agent != ss.Agent || r.Title != ss.Title || r.StartedAt != ss.StartedAt || r.ProjectID != d.project[r.ID] {
			t.Fatalf("session %s header = %+v", r.ID, r)
		}
		if r.ProjectID != 0 && r.Project == "" {
			t.Fatalf("session %s without project name", r.ID)
		}
	}
	// Page size is clamped, and a default applies.
	page, _ := s.Sessions(ctx, SessionQuery{Limit: 1000})
	if len(page.Items) != len(all) || page.NextCursor != "" {
		t.Fatalf("large limit: %d items", len(page.Items))
	}

	// Filters.
	f := Filter{From: genStart + 24*hourMS, To: genStart + 96*hourMS, Agent: "claude-code"}
	if got, want := idsOf(collect(f, 3)), expect(f, func(ss model.Session) bool { return ss.Agent == "claude-code" }); !slices.Equal(got, want) {
		t.Fatalf("agent+range filter\n got %v\nwant %v", got, want)
	}
	pid := testFilters(t, s)[6].ProjectID
	if got, want := idsOf(collect(Filter{ProjectID: pid}, 5)), expect(Filter{}, func(ss model.Session) bool { return d.project[ss.ID] == pid }); !slices.Equal(got, want) {
		t.Fatalf("project filter\n got %v\nwant %v", got, want)
	}
	// Active: the sessions with a request in the range, whenever they started;
	// a subagent's request counts for its parent.
	af := Filter{From: genStart + 30*hourMS, To: genStart + 33*hourMS}
	active := map[string]bool{}
	for _, r := range d.reqs {
		if inRange(af, r.TS) {
			active[owner(r.SessionID)] = true
		}
	}
	activeWant := expect(Filter{}, func(ss model.Session) bool { return active[ss.ID] })
	earlier := 0
	for _, id := range activeWant {
		if d.sessions[id].StartedAt < af.From {
			earlier++
		}
	}
	if len(activeWant) < 2 || earlier == 0 {
		t.Fatalf("active window holds %d sessions, %d started before it; widen it", len(activeWant), earlier)
	}
	if got := idsOf(collectQ(SessionQuery{Filter: af, Active: true}, 3)); !slices.Equal(got, activeWant) {
		t.Fatalf("active filter\n got %v\nwant %v", got, activeWant)
	}
	// A model used only by a subagent lists the parent.
	sub := collect(Filter{Model: "subonly"}, 5)
	if len(sub) != 1 || sub[0].Subagents == 0 {
		t.Fatalf("subagent model filter = %+v", sub)
	}
	usesModel := func(id, m string) bool {
		for _, r := range d.reqs {
			if owner(r.SessionID) == id && r.Model == m {
				return true
			}
		}
		return false
	}
	if got, want := idsOf(collect(Filter{Model: "m9"}, 4)), expect(Filter{}, func(ss model.Session) bool { return usesModel(ss.ID, "m9") }); !slices.Equal(got, want) {
		t.Fatalf("model filter\n got %v\nwant %v", got, want)
	}
	for _, o := range []string{"human", "automation", "subagent"} {
		rows := collect(Filter{Origin: o}, 6)
		for _, r := range rows {
			if r.Origin != o {
				t.Fatalf("origin filter %s returned %+v", o, r)
			}
		}
		n := 0
		for _, r := range all {
			if r.Origin == o {
				n++
			}
		}
		if len(rows) != n {
			t.Fatalf("origin %s: %d rows, want %d", o, len(rows), n)
		}
	}
	if _, err := s.Sessions(ctx, SessionQuery{Cursor: "!!"}); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("bad cursor: %v", err)
	}
}

func TestSessionDetail(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	s.SetPricer(testPricer)
	b := sampleBatch()
	// A second, smaller request and an advisor call in turn cc:t:1: context
	// is the largest main-conversation prompt.
	small := rq("cc:small", pID, base+6*minute, "opus", 1, 1, 10, 0)
	small.TurnID = "cc:t:1"
	adv := rq("cc:1:adv0", pID, base+5*minute, "opus", 90000, 10, 0, 0)
	adv.Kind, adv.TurnID = model.KindAdvisor, "cc:t:1"
	b.Requests = append(b.Requests, small, adv)
	applyOK(t, s, b)

	if _, err := s.Session(ctx, "claude-code:nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown session: %v", err)
	}
	d, err := s.Session(ctx, pID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Cwd != "/w/a" || d.FilePath != pFile || d.Client != "cli" || d.CLIVersion != "1.0" || !d.RawAvailable {
		t.Fatalf("detail header = %+v", d)
	}
	if d.Subagents != 1 || d.Project != "a" || d.Origin != "human" || d.Model != "opus" || d.Interrupts != 1 || d.Compacts != 1 {
		t.Fatalf("detail row = %+v", d.SessionRow)
	}
	// Errors: one API error and one failed tool call.
	if d.Errors != 2 || d.SessionRow.Turns != 2 || d.ActiveMS != 60000 {
		t.Fatalf("detail counts = %+v", d.SessionRow)
	}
	if len(d.Turns) != 2 || d.Turns[0].ID != "cc:t:1" {
		t.Fatalf("turns = %+v", d.Turns)
	}
	t1 := d.Turns[0]
	if t1.ContextTokens != 1500 || t1.Requests != 3 || t1.ToolCalls != 2 || t1.ToolFailures != 1 ||
		t1.Tokens.Input != 100+1+90000 || *t1.DurationMS != 60000 || t1.TTFTMS != nil {
		t.Fatalf("turn 1 = %+v", t1)
	}
	if d.Turns[1].DurationMS != nil || d.Turns[1].Ended != model.TurnOpen || d.Turns[1].Requests != 0 {
		t.Fatalf("turn 2 = %+v", d.Turns[1])
	}
	models := map[string]TableRow{}
	for _, m := range d.Models {
		models[m.Key] = m
	}
	if len(models) != 3 || models["opus"].APIErrors == nil || *models["opus"].APIErrors != 1 || models["unpriced"].UnpricedRequests != 1 ||
		models["opus"].UnrecordedCostUSD == 0 || models["opus"].AdvisorCostUSD == 0 || models["opus"].ToolFailures != 1 {
		t.Fatalf("models = %+v", d.Models)
	}
	if len(d.Tools) != 2 || d.Tools[0].Calls != 1 || (d.Tools[0].Name != "Bash" && d.Tools[1].Name != "Bash") {
		t.Fatalf("tools = %+v", d.Tools)
	}
	if len(d.Events) != 2 || d.Events[0].Kind != model.EventCompaction || d.Events[1].Kind != model.EventInterrupt {
		t.Fatalf("events = %+v", d.Events)
	}
	if len(d.Reported) != 1 || d.Reported[0].Model != "opus" || d.Reported[0].Tokens.Input != 1200 || d.Reported[0].CostUSD != 1.5 {
		t.Fatalf("reported = %+v", d.Reported)
	}

	// The Codex session has a tool call with unknown outcome.
	x, err := s.Session(ctx, xID)
	if err != nil {
		t.Fatal(err)
	}
	if len(x.Tools) != 1 || x.Tools[0].Unknown != 1 || x.Models[0].APIErrors != nil {
		t.Fatalf("codex detail tools = %+v models = %+v", x.Tools, x.Models)
	}

	if err := s.MarkMissing(ctx, pFile, base); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Session(ctx, pID); d.RawAvailable {
		t.Fatal("raw still available after MarkMissing")
	}
}

func TestToday(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	sh := mustLoc(t, "Asia/Shanghai")
	now := time.Date(2026, 3, 10, 15, 30, 0, 0, sh).UnixMilli()
	at := func(daysAgo, h, m int) int64 {
		return time.Date(2026, 3, 10-daysAgo, h, m, 0, 0, sh).UnixMilli()
	}
	const sid = "claude-code:today"
	b := Batch{Sessions: []model.Session{sess(sid, "", "", "/t.jsonl", at(8, 0, 0), now)}}
	b.Requests = []model.Request{
		rq("r1", sid, at(0, 1, 0), "opus", 1000, 0, 0, 0),
		rq("r2", sid, at(0, 15, 0), "haiku", 0, 1000, 0, 0),
		rq("r3", sid, at(0, 16, 0), "opus", 5000, 0, 0, 0), // after now
	}
	applyOK(t, s, b)

	today, err := s.Today(ctx, TodayQuery{Now: now, TZ: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if today.DayStart != time.Date(2026, 3, 9, 16, 0, 0, 0, time.UTC).UnixMilli() || today.Now != now {
		t.Fatalf("day start = %d", today.DayStart)
	}
	if today.Totals.Requests != 2 || !near(today.Totals.CostUSD, 0.003) || today.BaselineCostUSD != nil || today.BaselineTokens != nil {
		t.Fatalf("today = %s baseline %v %v", fmtTotals(today.Totals), today.BaselineCostUSD, today.BaselineTokens)
	}
	if len(today.ByModel) != 2 || today.ByModel[0].Key != "haiku" || len(today.RateLimits) != 0 {
		t.Fatalf("by model = %+v", today.ByModel)
	}

	// Previous days: day 1 before now's time, day 3 only after it (counts as
	// $0), day 5 before, day 8 outside the window.
	applyOK(t, s, Batch{Requests: []model.Request{
		rq("p1", sid, at(1, 10, 0), "opus", 2000, 0, 0, 0),
		rq("p3", sid, at(3, 20, 0), "opus", 9000, 0, 0, 0),
		rq("p5", sid, at(5, 9, 0), "opus", 4000, 0, 0, 0),
		rq("p8", sid, at(8, 9, 0), "opus", 7000, 0, 0, 0),
	}})
	today, err = s.Today(ctx, TodayQuery{Now: now, TZ: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if today.BaselineCostUSD == nil || !near(*today.BaselineCostUSD, (0.002+0+0.004)/3) {
		t.Fatalf("baseline = %v", deref(today.BaselineCostUSD))
	}
	if today.BaselineTokens == nil || !near(*today.BaselineTokens, (2000+0+4000)/3.0) {
		t.Fatalf("baseline tokens = %v", deref(today.BaselineTokens))
	}
	// UTC is the default zone.
	utc, _ := s.Today(ctx, TodayQuery{Now: now})
	if utc.DayStart != time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("utc day start = %d", utc.DayStart)
	}
}

func TestTodayRateLimitsByWindow(t *testing.T) {
	s := openTest(t)
	check := func(want ...model.RateLimit) {
		t.Helper()
		today, err := s.Today(context.Background(), TodayQuery{Now: base + minute})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.EqualFunc(today.RateLimits, want, func(got RateLimitRow, w model.RateLimit) bool {
			return got == RateLimitRow(w)
		}) {
			t.Fatalf("rate limits = %+v, want %+v", today.RateLimits, want)
		}
	}

	claude := model.RateLimit{Agent: "claude-code", Name: "seven_day", TS: base, WindowMinutes: 10080, UsedPercent: 30}
	short := model.RateLimit{Agent: "codex", Name: "primary", TS: base - 8*day, WindowMinutes: 300, ResetsAt: base - 8*day + 5*hourMS}
	weekly := model.RateLimit{Agent: "codex", Name: "secondary", TS: base - 8*day, WindowMinutes: 10080, UsedPercent: 70, ResetsAt: base - day}
	applyOK(t, s, Batch{RateLimits: []model.RateLimit{claude, short, weekly}})
	check(claude, short, weekly)

	// Codex now reports only the weekly window, under primary.
	current := model.RateLimit{Agent: "codex", Name: "primary", TS: base, WindowMinutes: 10080, UsedPercent: 10, ResetsAt: base + 7*day}
	applyOK(t, s, Batch{RateLimits: []model.RateLimit{current}})
	check(claude, current)

	// A newer secondary wins even when neither reading has expired.
	current.Name, current.TS, current.UsedPercent = "secondary", base+minute, 11
	applyOK(t, s, Batch{RateLimits: []model.RateLimit{current}})
	check(claude, current)
}

func TestListsAndOverview(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	s.SetPricer(testPricer)
	applyOK(t, s, sampleBatch())
	applyOK(t, s, Batch{File: FileState{Path: xFile, Agent: "codex", SessionID: xID, ParserVersion: 1,
		UnknownTypes: map[string]int{"x": 3, "y": 1}, LastError: "boom"}})
	applyOK(t, s, Batch{File: FileState{Path: "/f/x2.jsonl", Agent: "codex", ParserVersion: 1, UnknownTypes: map[string]int{"x": 1}}})
	if err := s.MarkMissing(ctx, "/f/x2.jsonl", 5); err != nil {
		t.Fatal(err)
	}

	ps, err := s.Projects(ctx)
	if err != nil || len(ps) != 2 || ps[0].Name != "a" || ps[1].Root != "/w/b" || ps[1].Kind != "repo" {
		t.Fatalf("projects = %+v %v", ps, err)
	}
	ms, err := s.Models(ctx)
	if err != nil || !slices.Equal(ms, []string{"gpt", "haiku", "opus", "unpriced"}) {
		t.Fatalf("models = %v %v", ms, err)
	}
	if err := s.Prune(ctx, base+24*hourMS); err != nil {
		t.Fatal(err)
	}
	if ms, _ := s.Models(ctx); len(ms) != 4 {
		t.Fatalf("models after prune = %v", ms)
	}

	ov, err := s.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ov.RetentionCutoff != base+24*hourMS || len(ov.Agents) != 2 {
		t.Fatalf("overview = %+v", ov)
	}
	cc, cx := ov.Agents[0], ov.Agents[1]
	if cc.Agent != "claude-code" || cc.Files != 1 || cc.Sessions != 2 || cc.UnknownTypes["x"] != 2 || cc.Requests != 0 {
		t.Fatalf("claude-code overview = %+v", cc)
	}
	if cx.Files != 2 || cx.MissingFiles != 1 || cx.FileErrors != 1 || cx.Sessions != 1 || cx.UnknownTypes["x"] != 4 || cx.UnknownTypes["y"] != 1 {
		t.Fatalf("codex overview = %+v", cx)
	}

	// Before the prune, request counts and time span.
	s2 := openTest(t)
	applyOK(t, s2, sampleBatch())
	ov, _ = s2.Overview(ctx)
	if c := ov.Agents[0]; c.Requests != 6 || c.FirstTS != base+5*minute || c.LastTS != base+130*minute {
		t.Fatalf("claude-code requests = %+v", c)
	}
	if ov.Agents[1].Requests != 4 || ov.RetentionCutoff != 0 {
		t.Fatalf("codex requests = %+v", ov.Agents[1])
	}
}

func TestOverviewAfterPartialPrune(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	applyOK(t, s, sampleBatch())
	// The first hour's rollup still includes the pruned request at minute 5.
	if err := s.Prune(ctx, base+30*minute); err != nil {
		t.Fatal(err)
	}
	// A late import before the cutoff has no live rollup. The last request
	// failed, so it affects the end time but not the successful count.
	late := rq("late", xID, base+minute, "gpt", 1, 1, 0, 0)
	failed := rq("failed", xID, base+4*hourMS, "gpt", 0, 0, 0, 0)
	failed.ErrorType = model.ErrRateLimit
	applyOK(t, s, Batch{Requests: []model.Request{late, failed}})
	ov, err := s.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if a := ov.Agents[0]; a.Requests != 5 || a.FirstTS != base+40*minute || a.LastTS != base+130*minute {
		t.Fatalf("claude-code overview = %+v", a)
	}
	if a := ov.Agents[1]; a.Requests != 4 || a.FirstTS != late.TS || a.LastTS != failed.TS {
		t.Fatalf("codex overview = %+v", a)
	}
}

// TestJSONTurnsCollision checks that the session turn count (turn_count) and
// the turn list (turns) of SessionDetail both survive encoding.
func TestJSONTurnsCollision(t *testing.T) {
	b, err := json.Marshal(SessionDetail{SessionRow: SessionRow{Turns: 5}, Turns: []TurnRow{{ID: "t1"}}})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	list, isList := m["turns"].([]any)
	if !isList || len(list) != 1 || m["turn_count"] != float64(5) {
		t.Fatalf("turns = %v, turn_count = %v", m["turns"], m["turn_count"])
	}
}

func TestIdempotentGeneratedDataset(t *testing.T) {
	s, d := loadedDataset(t)
	first := dump(t, s)
	for _, b := range d.batches { // the opposite order of the first load
		applyOK(t, s, b)
	}
	sameDump(t, "generated dataset applied again", first, dump(t, s))
	checkRollups(t, s, "generated dataset")
}
