package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

func TestReviewsAndReports(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if _, ok, err := s.Review(ctx, pID); ok || err != nil {
		t.Fatalf("missing review: %v %v", ok, err)
	}
	body := `{"not": "parsed", "x": [1, 2]}`
	r := ReviewRow{SessionID: pID, Fingerprint: "f1", Reviewer: "claude-code/opus", Body: body, InputTokens: 10, OutputTokens: 20, CostUSD: 0.5}
	if err := s.SaveReview(ctx, r); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Review(ctx, pID)
	if err != nil || !ok || got.Body != body || got.Fingerprint != "f1" || got.CostUSD != 0.5 ||
		got.CreatedAt < time.Now().Add(-time.Minute).UnixMilli() {
		t.Fatalf("review = %+v %v %v", got, ok, err)
	}
	r.Fingerprint, r.Body, r.CreatedAt = "f2", "not json at all", 7
	if err := s.SaveReview(ctx, r); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.Review(ctx, pID); got != r {
		t.Fatalf("replaced review = %+v, want %+v", got, r)
	}
	if err := s.SaveReview(ctx, ReviewRow{}); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("review without session: %v", err)
	}

	if ms, err := s.Reports(ctx); err != nil || ms == nil || len(ms) != 0 {
		t.Fatalf("empty reports = %v %v", ms, err)
	}
	for _, rr := range []ReportRow{
		{ReportMeta: ReportMeta{ID: "w1", From: 1, To: 2, CreatedAt: 100}, Body: "a"},
		{ReportMeta: ReportMeta{ID: "w3", From: 3, To: 4, CreatedAt: 300}, Body: "c"},
		{ReportMeta: ReportMeta{ID: "w2", From: 2, To: 3, CreatedAt: 300}, Body: "b"},
	} {
		if err := s.SaveReport(ctx, rr); err != nil {
			t.Fatal(err)
		}
	}
	ms, _ := s.Reports(ctx)
	if len(ms) != 3 || ms[0].ID != "w3" || ms[1].ID != "w2" || ms[2].ID != "w1" || ms[2].From != 1 || ms[2].To != 2 {
		t.Fatalf("reports = %+v", ms)
	}
	if err := s.SaveReport(ctx, ReportRow{ReportMeta: ReportMeta{ID: "w1", From: 5, To: 6, CreatedAt: 400}, Body: "a2"}); err != nil {
		t.Fatal(err)
	}
	rep, ok, err := s.Report(ctx, "w1")
	if err != nil || !ok || rep.Body != "a2" || rep.From != 5 || rep.CreatedAt != 400 {
		t.Fatalf("report = %+v %v %v", rep, ok, err)
	}
	if ms, _ := s.Reports(ctx); len(ms) != 3 || ms[0].ID != "w1" {
		t.Fatalf("reports after replace = %+v", ms)
	}
	if _, ok, err := s.Report(ctx, "nope"); ok || err != nil {
		t.Fatalf("missing report: %v %v", ok, err)
	}
	if err := s.SaveReport(ctx, ReportRow{}); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("report without id: %v", err)
	}

	// ResetFile and Prune leave reviews and reports alone.
	applyOK(t, s, sampleBatch())
	if err := s.ResetFile(ctx, pFile); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(ctx, base+1000*hourMS); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Review(ctx, pID); !ok {
		t.Fatal("review lost")
	}
	if ms, _ := s.Reports(ctx); len(ms) != 3 {
		t.Fatal("reports lost")
	}
}

func TestRecordRequests(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	s.SetPricer(testPricer)
	applyOK(t, s, sampleBatch())
	files := countRows(t, s, "SELECT COUNT(*) FROM source_files")

	const sid = "tokendot:review-1"
	session := model.Session{ID: sid, Agent: model.AgentClaudeCode, Title: "review", StartedAt: base + 20*minute, LastAt: base + 150*minute}
	mk := func(id string, ts int64, in int64) model.Request {
		r := rq(id, sid, ts, "opus", in, 100, 0, 0)
		r.Origin = model.OriginTokenDot
		r.CostUSD = testPricer(r)
		return r
	}
	reqs := []model.Request{mk("td:1", base+30*minute, 1000), mk("td:2", base+150*minute, 2000)}
	if err := s.RecordRequests(ctx, session, reqs); err != nil {
		t.Fatal(err)
	}
	checkRollups(t, s, "record")
	if countRows(t, s, "SELECT COUNT(*) FROM source_files") != files {
		t.Fatal("RecordRequests wrote a source file")
	}
	if countRows(t, s, "SELECT COUNT(*) FROM requests WHERE session_id = ? AND kind = 'unrecorded'", sid) != 0 {
		t.Fatal("RecordRequests reconciled")
	}

	want := *reqs[0].CostUSD + *reqs[1].CostUSD
	f := Filter{From: base, To: base + 4*hourMS, Origin: string(model.OriginTokenDot)}
	for _, rollup := range []bool{true, false} {
		sum, err := s.summary(ctx, f, rollup)
		if err != nil {
			t.Fatal(err)
		}
		if sum.Current.Requests != 2 || !near(sum.Current.CostUSD, want) || sum.Current.Tokens.Input != 3000 {
			t.Fatalf("tokendot summary (rollup %v) = %s", rollup, fmtTotals(sum.Current))
		}
	}
	rows, err := s.Table(ctx, TableQuery{Filter: Filter{From: base, To: base + 4*hourMS}, Group: GroupOrigin})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rows {
		if r.Key == "tokendot" {
			found = r.Requests == 2 && near(r.CostUSD, want)
		}
	}
	if !found {
		t.Fatalf("table by origin = %+v", rows)
	}
	ser, err := s.Series(ctx, SeriesQuery{Filter: f, Measure: MeasureCost, Group: GroupOrigin, Bucket: BucketHour})
	if err != nil || len(ser.Series) != 1 || ser.Series[0].Key != "tokendot" || !near(total(ser.Series[0]), want) {
		t.Fatalf("series = %+v %v", ser, err)
	}
	page, err := s.Sessions(ctx, SessionQuery{Filter: Filter{Origin: "tokendot"}})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != sid || page.Items[0].Origin != "tokendot" || page.Items[0].Title != "review" {
		t.Fatalf("sessions = %+v %v", page, err)
	}
	if all, _ := s.Sessions(ctx, SessionQuery{}); len(all.Items) != 3 {
		t.Fatalf("all sessions = %d", len(all.Items))
	}
	d, err := s.Session(ctx, sid)
	if err != nil || d.RawAvailable || d.FilePath != "" || d.CostUSD == 0 {
		t.Fatalf("detail = %+v %v", d, err)
	}

	// Idempotent.
	first := dump(t, s)
	if err := s.RecordRequests(ctx, session, reqs); err != nil {
		t.Fatal(err)
	}
	sameDump(t, "record twice", first, dump(t, s))

	// An update that moves a request to another hour.
	moved := mk("td:1", base+200*minute, 1000)
	if err := s.RecordRequests(ctx, session, []model.Request{moved}); err != nil {
		t.Fatal(err)
	}
	checkRollups(t, s, "record moved")

	// The ownership rule applies: a request ID owned by an earlier session
	// is ignored.
	steal := mk("cc:1", base+40*minute, 5)
	if err := s.RecordRequests(ctx, session, []model.Request{steal}); err != nil {
		t.Fatal(err)
	}
	if got, _ := requestRow(t, s, "cc:1"); got.SessionID != pID {
		t.Fatalf("cc:1 moved to %s", got.SessionID)
	}
	checkRollups(t, s, "record ownership")
}

func TestPruneAndDeleteInsightData(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	applyOK(t, s, sampleBatch())
	const day = 24 * hourMS
	now := base + 30*day
	for _, r := range []ReviewRow{
		{SessionID: pID, Body: "{}", CreatedAt: now - day},          // recent: kept
		{SessionID: cID, Body: "{}", CreatedAt: now - 20*day},       // too old
		{SessionID: "claude-code:gone", Body: "{}", CreatedAt: now}, // its session no longer exists
	} {
		if err := s.SaveReview(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []ReportRow{
		{ReportMeta: ReportMeta{ID: "old", From: base, To: base + 7*day, CreatedAt: base + 7*day}, Body: "{}"},
		{ReportMeta: ReportMeta{ID: "new", From: now - 7*day, To: now, CreatedAt: now}, Body: "{}"},
	} {
		if err := s.SaveReport(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if reviews, reports, err := s.InsightCounts(ctx); err != nil || reviews != 3 || reports != 2 {
		t.Fatalf("counts = %d, %d, %v; want 3, 2", reviews, reports, err)
	}

	if err := s.PruneInsight(ctx, now-14*day, base+10*day); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{pID: true, cID: false, "claude-code:gone": false} {
		if _, ok, _ := s.Review(ctx, id); ok != want {
			t.Errorf("review %s kept = %v, want %v", id, ok, want)
		}
	}
	if ms, _ := s.Reports(ctx); len(ms) != 1 || ms[0].ID != "new" {
		t.Errorf("reports after prune = %+v, want only new", ms)
	}

	sessions := countRows(t, s, "SELECT COUNT(*) FROM sessions")
	if err := s.DeleteInsightData(ctx); err != nil {
		t.Fatal(err)
	}
	if reviews, reports, err := s.InsightCounts(ctx); err != nil || reviews != 0 || reports != 0 {
		t.Errorf("counts after delete = %d, %d, %v; want 0, 0", reviews, reports, err)
	}
	if countRows(t, s, "SELECT COUNT(*) FROM sessions") != sessions {
		t.Error("deleting analysis data touched sessions")
	}
}
