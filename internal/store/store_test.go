package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "tokendot.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOpenPragmasAndSchema(t *testing.T) {
	ctx := context.Background()
	// File names with what an SQLite URI path must escape (%, # and ?) or
	// may keep (spaces, non-ASCII letters, &, =, +, ;). A literal "%3F" would
	// turn into '?' if '%' were not escaped. Windows forbids '?' in names.
	names := []string{"Application Support/數據 a#b%20.db", "x/a%3Fb&c=d+e;f.db"}
	if runtime.GOOS != "windows" {
		names = append(names, "x/a?b.db")
	}
	for _, name := range names {
		p := filepath.Join(t.TempDir(), filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		s, err := Open(ctx, p)
		if err != nil {
			t.Fatalf("open %q: %v", name, err)
		}
		s.Close()
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("database not at %q: %v", p, err)
		}
	}
	if runtime.GOOS != "windows" {
		// A path starting with "//", as a UNC path does on Windows, must not
		// be read as file://<host>/...; on Unix it is the same as "/".
		p := "/" + filepath.Join(t.TempDir(), "unc.db")
		s, err := Open(ctx, p)
		if err != nil {
			t.Fatalf("open %q: %v", p, err)
		}
		s.Close()
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("database not at %q: %v", p, err)
		}
	}
	path := filepath.Join(t.TempDir(), "a#b%3F.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	var mode string
	var fk, ver, tables int
	if err := s.w.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if err := s.r.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if err := s.r.QueryRowContext(ctx, "PRAGMA user_version").Scan(&ver); err != nil {
		t.Fatal(err)
	}
	if err := s.r.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table'").Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" || fk != 1 || ver != schemaVersion || tables != 17 {
		t.Fatalf("journal_mode=%s foreign_keys=%d user_version=%d tables=%d", mode, fk, ver, tables)
	}
	// Both pools sort in memory (2 = MEMORY), so grouped queries write no temp files.
	for _, db := range []*sql.DB{s.w, s.r} {
		var temp int
		if err := db.QueryRowContext(ctx, "PRAGMA temp_store").Scan(&temp); err != nil {
			t.Fatal(err)
		}
		if temp != 2 {
			t.Fatalf("temp_store=%d", temp)
		}
	}
	// Readers map the file, so parallel queries share the file cache rather
	// than each reading pages with pread. A build without mmap reports 0.
	var mmap int64
	if err := s.r.QueryRowContext(ctx, "PRAGMA mmap_size").Scan(&mmap); err != nil {
		t.Fatal(err)
	}
	if mmap < 1<<30 {
		t.Fatalf("reader mmap_size=%d", mmap)
	}
	// The reader pool must refuse writes.
	if _, err := s.r.ExecContext(ctx, "INSERT INTO settings VALUES('x','y')"); err == nil {
		t.Fatal("reader accepted a write")
	}
	s.Close()

	// Reopening an existing database keeps it and does not reapply the schema.
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database not at the given path: %v", err)
	}
}

func TestURIPath(t *testing.T) {
	cases := map[string]string{
		"/a b/數據 #%?.db": "/a b/數據 %23%25%3F.db",
		"//host/x.db":    "////host/x.db",
		"rel/x.db":       "rel/x.db",
	}
	if runtime.GOOS == "windows" {
		cases = map[string]string{
			`C:\a b\數據 #%.db`:   "/C:/a b/數據 %23%25.db",
			"c:/x.db":           "/c:/x.db",
			`\\host\share\x.db`: "////host/share/x.db",
			`rel\x.db`:          "rel/x.db",
		}
	}
	for in, want := range cases {
		if got := uriPath(in); got != want {
			t.Errorf("uriPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSettingsAndPrices(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)

	if _, ok, err := s.Setting(ctx, "theme"); err != nil || ok {
		t.Fatalf("missing setting: ok=%v err=%v", ok, err)
	}
	for _, v := range []string{"dark", "light"} {
		if err := s.SetSetting(ctx, "theme", v); err != nil {
			t.Fatal(err)
		}
		got, ok, err := s.Setting(ctx, "theme")
		if err != nil || !ok || got != v {
			t.Fatalf("setting = %q %v %v, want %q", got, ok, err, v)
		}
	}
	if err := s.SetSetting(ctx, retentionKey, "1"); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("reserved key write: %v", err)
	}
	if err := s.Prune(ctx, 5*hourMS); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Setting(ctx, retentionKey); ok {
		t.Fatal("reserved key readable")
	}

	p := PriceOverride{Model: "m1", Input: 1, Output: 2, CacheRead: 0.1, CacheWrite5m: 1.25, CacheWrite1h: 2, UpdatedAt: 42}
	if err := s.SetPriceOverride(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPriceOverride(ctx, PriceOverride{Model: "a0", Input: 3}); err != nil {
		t.Fatal(err)
	}
	p.Output = 5
	if err := s.SetPriceOverride(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, err := s.PriceOverrides(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Model != "a0" || got[0].UpdatedAt == 0 || got[1] != p {
		t.Fatalf("overrides = %+v", got)
	}
	if err := s.DeletePriceOverride(ctx, "a0"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePriceOverride(ctx, "nope"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.PriceOverrides(ctx)
	if len(got) != 1 || got[0] != p {
		t.Fatalf("after delete = %+v", got)
	}
}

// TestConcurrentWritesAndReads runs applies, reprices and queries in
// parallel; writes must serialize without SQLITE_BUSY and reads must not block.
func TestConcurrentWritesAndReads(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	s.SetPricer(testPricer)
	d := genDataset(3)
	done := make(chan error, 8)
	for w := range 3 {
		go func() {
			for i := w; i < len(d.batches); i += 3 {
				if err := s.Apply(ctx, d.batches[i]); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
	}
	go func() {
		for range 5 {
			if err := s.Reprice(ctx); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for range 4 {
		go func() {
			for range 20 {
				if _, err := s.Summary(ctx, Filter{From: genStart, To: genEnd}); err != nil {
					done <- err
					return
				}
				if _, err := s.Sessions(ctx, SessionQuery{}); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
	}
	for range 8 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	checkRollups(t, s, "concurrent")
}
