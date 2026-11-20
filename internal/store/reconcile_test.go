package store

import (
	"context"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

// reconcileFixture is a parent with two subagents, message and advisor
// requests on two models, and one report (seq 0) at base+60m.
func reconcileFixture() (parent, sub1, sub2 Batch) {
	const p, c1, c2 = "claude-code:p1", "claude-code:p1/agent-a", "claude-code:p1/agent-b"
	parent = Batch{
		File:     FileState{Path: "/p1.jsonl", Agent: "claude-code", SessionID: p, ParserVersion: 1},
		Sessions: []model.Session{sess(p, "", "", "/p1.jsonl", base, base+4*hourMS)},
	}
	add := func(b *Batch, r model.Request, origin model.Origin, kind model.RequestKind, cw1h int64) {
		r.Origin, r.Kind, r.CacheWrite1hTokens = origin, kind, cw1h
		b.Requests = append(b.Requests, r)
	}
	add(&parent, rq("cc:a", p, base+10*minute, "opus", 100, 200, 1000, 400), model.OriginHuman, model.KindMessage, 100)
	add(&parent, rq("cc:b", p, base+20*minute, "opus", 50, 100, 500, 200), model.OriginHuman, model.KindMessage, 0)
	add(&parent, rq("cc:b:adv0", p, base+20*minute, "opus", 1000, 50, 0, 0), model.OriginHuman, model.KindAdvisor, 0)
	add(&parent, rq("cc:c", p, base+30*minute, "haiku", 10, 20, 0, 0), model.OriginAutomation, model.KindMessage, 0)
	// After the report: not counted until a newer report covers it.
	add(&parent, rq("cc:late", p, base+3*hourMS, "opus", 900, 0, 0, 0), model.OriginHuman, model.KindMessage, 0)
	parent.Reported = []model.ReportedCost{
		{SessionID: p, Seq: 0, TS: base + hourMS, Model: "opus", InputTokens: 1200, OutputTokens: 400, CacheReadTokens: 2000, CacheWriteTokens: 700, SrcOff: 50},
		// Input below the parsed 11 must clamp to 0.
		{SessionID: p, Seq: 0, TS: base + hourMS, Model: "haiku", InputTokens: 5, OutputTokens: 30, CacheReadTokens: 3, CacheWriteTokens: 4, SrcOff: 50},
	}

	sub1 = Batch{
		File:     FileState{Path: "/p1/a.jsonl", Agent: "claude-code", SessionID: c1, ParserVersion: 1},
		Sessions: []model.Session{sess(c1, p, "", "/p1/a.jsonl", base+35*minute, base+45*minute)},
	}
	add(&sub1, rq("cc:d", c1, base+40*minute, "opus", 5, 10, 100, 0), model.OriginSubagent, model.KindMessage, 0)
	sub2 = Batch{
		File:     FileState{Path: "/p1/b.jsonl", Agent: "claude-code", SessionID: c2, ParserVersion: 1},
		Sessions: []model.Session{sess(c2, p, "", "/p1/b.jsonl", base+48*minute, base+55*minute)},
	}
	add(&sub2, rq("cc:e", c2, base+50*minute, "haiku", 1, 2, 3, 4), model.OriginSubagent, model.KindMessage, 4)
	return parent, sub1, sub2
}

func wantDerived(t *testing.T, s *Store, id string, ts int64, in, out, cr, cw, cw1h int64, origin model.Origin) model.Request {
	t.Helper()
	r, ok := requestRow(t, s, id)
	if !ok {
		t.Fatalf("derived row %s missing", id)
	}
	if r.Kind != model.KindUnrecorded || r.TS != ts || r.Origin != origin || r.SessionID != "claude-code:p1" ||
		r.InputTokens != in || r.OutputTokens != out || r.CacheReadTokens != cr || r.CacheWriteTokens != cw ||
		r.CacheWrite1hTokens != cw1h {
		t.Fatalf("derived %s = %+v\nwant ts=%d in=%d out=%d cr=%d cw=%d cw1h=%d origin=%s", id, r, ts, in, out, cr, cw, cw1h, origin)
	}
	return r
}

func TestReconciliation(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	s.SetPricer(testPricer)
	parent, sub1, sub2 := reconcileFixture()

	// Subagents first: their parent has no row yet, which must be harmless.
	applyOK(t, s, sub1)
	if containsKind(t, s, "unrecorded") {
		t.Fatal("derived rows without a parent")
	}
	applyOK(t, s, parent)
	checkRollups(t, s, "parent")

	// opus parsed up to the report: in 100+50+1000+5, out 200+100+50+10,
	// cache read 1000+500+100, cache write 600 of which 100 is the 1-hour tier.
	opus := wantDerived(t, s, "cc:unrec:p1:opus", base+hourMS, 45, 40, 400, 100, 16, model.OriginHuman)
	if opus.CostUSD == nil || !near(*opus.CostUSD, *testPricer(opus)) || opus.SrcOff != 50 {
		t.Fatalf("derived cost = %v src_off = %d", opus.CostUSD, opus.SrcOff)
	}
	if want := (45*1 + 40*2 + 400*0.1 + 84*1.25 + 16*2) / 1e6; !near(*opus.CostUSD, want) {
		t.Fatalf("derived cost = %v, want %v", *opus.CostUSD, want)
	}
	// haiku parsed: in 10, out 20; the input difference is negative.
	wantDerived(t, s, "cc:unrec:p1:haiku", base+hourMS, 0, 10, 3, 4, 0, model.OriginHuman)

	// The second subagent arrives after its parent and re-derives it.
	applyOK(t, s, sub2)
	checkRollups(t, s, "second subagent")
	if _, ok := requestRow(t, s, "cc:unrec:p1:haiku"); ok {
		r, _ := requestRow(t, s, "cc:unrec:p1:haiku")
		// in 11 > 5, out 22 < 30, cache read 3 = 3, cache write 4 = 4.
		if r.InputTokens != 0 || r.OutputTokens != 8 || r.CacheReadTokens != 0 || r.CacheWriteTokens != 0 {
			t.Fatalf("haiku after second subagent = %+v", r)
		}
	} else {
		t.Fatal("haiku row disappeared although output still differs")
	}

	// A newer report replaces the old rows; haiku is absent from it, and the
	// late request is now covered.
	newer := Batch{Reported: []model.ReportedCost{
		{SessionID: "claude-code:p1", Seq: 1, TS: base + 4*hourMS, Model: "opus", InputTokens: 2100, OutputTokens: 360, CacheReadTokens: 1600, CacheWriteTokens: 600, SrcOff: 90},
	}}
	applyOK(t, s, newer)
	checkRollups(t, s, "newer report")
	if _, ok := requestRow(t, s, "cc:unrec:p1:haiku"); ok {
		t.Fatal("haiku row survived a report without haiku")
	}
	// in 2100-(1155+900)=45, everything else matches exactly.
	wantDerived(t, s, "cc:unrec:p1:opus", base+4*hourMS, 45, 0, 0, 0, 0, model.OriginHuman)
	if n := countRows(t, s, "SELECT COUNT(*) FROM rollup_hourly WHERE kind = 'unrecorded' AND hour = ?", base+hourMS); n != 0 {
		t.Fatal("rollup still holds the replaced derived rows")
	}

	// All four differences zero: no row at all.
	exact := Batch{Reported: []model.ReportedCost{
		{SessionID: "claude-code:p1", Seq: 2, TS: base + 4*hourMS, Model: "opus", InputTokens: 2055, OutputTokens: 360, CacheReadTokens: 1600, CacheWriteTokens: 600},
	}}
	applyOK(t, s, exact)
	if containsKind(t, s, "unrecorded") {
		t.Fatal("derived row for a zero difference")
	}
	checkRollups(t, s, "zero difference")

	// Resetting the parent's file drops its reports, then re-ingesting it
	// brings the seq-0 rows back.
	if err := s.ResetFile(ctx, "/p1.jsonl"); err != nil {
		t.Fatal(err)
	}
	if containsKind(t, s, "unrecorded") {
		t.Fatal("derived rows survived parent reset")
	}
	applyOK(t, s, parent)
	wantDerived(t, s, "cc:unrec:p1:opus", base+hourMS, 45, 40, 400, 100, 16, model.OriginHuman)
	// Resetting a subagent file re-derives the parent without that subagent.
	if err := s.ResetFile(ctx, "/p1/a.jsonl"); err != nil {
		t.Fatal(err)
	}
	wantDerived(t, s, "cc:unrec:p1:opus", base+hourMS, 50, 50, 500, 100, 16, model.OriginHuman)
	checkRollups(t, s, "reset subagent")

	rows, err := s.Reconcile(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Model != "haiku" || rows[1].Model != "opus" {
		t.Fatalf("reconcile rows = %+v", rows)
	}
	o := rows[1]
	if o.Sessions != 1 || o.Reported != (Tokens{1200, 400, 2000, 700}) || o.Parsed != (Tokens{1150, 350, 1500, 600}) ||
		o.Unrecorded != (Tokens{50, 50, 500, 100}) {
		t.Fatalf("reconcile opus = %+v", o)
	}
	if rows, _ := s.Reconcile(ctx, Filter{Agent: "codex"}); len(rows) != 0 {
		t.Fatalf("codex reconcile = %+v", rows)
	}
	if rows, _ := s.Reconcile(ctx, Filter{Model: "opus"}); len(rows) != 1 || rows[0].Model != "opus" {
		t.Fatalf("model filter = %+v", rows)
	}
	if rows, _ := s.Reconcile(ctx, Filter{From: base + 2*hourMS, To: base + 3*hourMS}); len(rows) != 0 {
		t.Fatalf("range filter = %+v", rows)
	}
}

func TestReconcileOriginWithoutRequests(t *testing.T) {
	s := openTest(t)
	s.SetPricer(testPricer)
	const p = "claude-code:solo"
	applyOK(t, s, Batch{
		Sessions: []model.Session{sess(p, "", "", "/solo.jsonl", base, base)},
		Reported: []model.ReportedCost{{SessionID: p, TS: base + minute, Model: "opus", OutputTokens: 10}},
	})
	r, ok := requestRow(t, s, "cc:unrec:solo:opus")
	if !ok || r.Origin != model.OriginAutomation || r.OutputTokens != 10 {
		t.Fatalf("derived = %+v %v", r, ok)
	}
}

func TestReconcileNoPricer(t *testing.T) {
	s := openTest(t)
	parent, _, _ := reconcileFixture()
	applyOK(t, s, parent)
	r, ok := requestRow(t, s, "cc:unrec:p1:opus")
	if !ok || r.CostUSD != nil {
		t.Fatalf("derived without pricer = %+v", r)
	}
	// Unpriced derived rows count as unpriced requests.
	sum, err := s.Summary(context.Background(), Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Current.UnpricedRequests != 2 || sum.Current.UnrecordedCostUSD != 0 {
		t.Fatalf("summary = %+v", sum.Current)
	}
	checkRollups(t, s, "no pricer")
}

func TestReconcileSkipsCodex(t *testing.T) {
	s := openTest(t)
	s.SetPricer(testPricer)
	applyOK(t, s, Batch{
		Sessions: []model.Session{sess("codex:c1", "", "", "/c1.jsonl", base, base)},
		Requests: []model.Request{rq("cx:1", "codex:c1", base, "gpt", 1, 1, 1, 0)},
		Reported: []model.ReportedCost{{SessionID: "codex:c1", TS: base + minute, Model: "gpt", InputTokens: 100, OutputTokens: 100}},
	})
	if containsKind(t, s, "unrecorded") {
		t.Fatal("codex session got derived rows")
	}
}
