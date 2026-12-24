package codex

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/710leo/tokendot/internal/model"
)

// TestCompressedRollout reads a session file as Codex compresses it: the same
// records, with the same offsets, as from the plain file.
func TestCompressedRollout(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	dir := filepath.Join(root, "sessions", "2026", "11", "01")
	name := filepath.Join(dir, filepath.Base(syntheticFn))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data := joinLines(lMeta, lStart, lCtx)
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	packed := name + ".zst"
	if err := os.WriteFile(packed, enc.EncodeAll(data, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New()
	if !a.Match(name) || !a.Match(packed) || a.Match(packed+".tmp") {
		t.Errorf("Match: plain %v, compressed %v", a.Match(name), a.Match(packed))
	}
	if other, compressed := a.OtherName(packed); other != name || !compressed {
		t.Errorf("OtherName = %q, %v", other, compressed)
	}
	read := func(path string, r io.Reader) ([]model.Record, int64) {
		var out []model.Record
		res, err := a.Parse(context.Background(), model.SourceFile{Path: path, Agent: a.Name()}, r, 0, func(r model.Record) {
			if s, ok := r.(model.Session); ok {
				s.FilePath = ""
				r = s
			}
			out = append(out, r)
		})
		if err != nil {
			t.Fatal(err)
		}
		return out, res.NextOffset
	}
	f, err := os.Open(packed)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, off := read(packed, f)
	r, err := Open(packed)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	want, wantOff := read(name, r)
	if len(got) == 0 || !reflect.DeepEqual(got, want) || off != wantOff || off != int64(len(data)) {
		t.Errorf("compressed: %d records up to %d, plain: %d up to %d of %d bytes", len(got), off, len(want), wantOff, len(data))
	}
	if _, err := a.Parse(context.Background(), model.SourceFile{Path: packed}, io.LimitReader(mustOpen(t, packed), 20), 0, func(model.Record) {}); err == nil {
		t.Error("a damaged file must be an error")
	}
}

func mustOpen(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}
