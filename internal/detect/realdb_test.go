package detect

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/pricing"
)

// TestRealDatabase runs the detectors read-only on a real database named by
// TOKENDOT_REAL_DB. It logs numbers only: no titles, projects or paths.
func TestRealDatabase(t *testing.T) {
	path := os.Getenv("TOKENDOT_REAL_DB")
	if path == "" {
		t.Skip("TOKENDOT_REAL_DB not set")
	}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	t.Logf("schema version %d", version)
	if version < 2 {
		// The two columns of schema 2 are missing. Temp views shadow the
		// tables on this one connection with the columns as 0; the database
		// itself stays read-only. unverified_edits and opener_without_anchor
		// are meaningless then.
		db.SetMaxOpenConns(1)
		for _, q := range []string{
			"CREATE TEMP VIEW turns AS SELECT *, 0 AS prompt_flags FROM main.turns",
			"CREATE TEMP VIEW tool_calls AS SELECT *, 0 AS verify FROM main.tool_calls",
		} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
	}
	prices, err := pricing.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	e := New(db, &fakeStates{}, prices)
	start := time.Now()
	ws, err := e.gridResults(context.Background(), start.UnixMilli(), time.Local)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("computed in %v with %d queries", time.Since(start), e.queries.Load())
	cur := ws[len(ws)-1]
	for _, d := range detectorList {
		r := cur.det[d.id]
		var vals []string
		for _, w := range ws {
			vals = append(vals, fmtPtr(w.det[d.id].metric))
		}
		t.Logf("%-22s hit=%-5v metric=%v impact=%s usd=%.2f low=%.2f high=%.2f params=%v",
			d.id, r.hit, vals, r.impact.Kind, r.impact.USD, r.impact.Low, r.impact.High, r.params)
	}
	for _, g := range cur.good {
		t.Logf("good %s %v", g.ID, g.Params)
	}
}
