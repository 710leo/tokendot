package model

import "testing"

func TestFileExts(t *testing.T) {
	for _, c := range []struct {
		paths []string
		want  string
	}{
		{[]string{"/a/b.go", "/a/c.go", "web/App.TSX"}, "go,tsx"},
		{[]string{`C:\work\main.rs`}, "rs"},
		{[]string{"/a/.gitignore", "/a/Makefile", "/a.b/README", "x.", ""}, ""},
		{[]string{"/a/v1.2 notes"}, ""},
		{[]string{"/a/archive.tar.gz"}, "gz"},
	} {
		if got := FileExts(c.paths...); got != c.want {
			t.Errorf("FileExts(%q) = %q, want %q", c.paths, got, c.want)
		}
	}
}

func TestEditExts(t *testing.T) {
	for args, want := range map[string]string{
		`{"file_path":"/w/a.go","new_string":"path/to.py"}`: "go",
		`{"filePath":"/w/a.ts"}`:                            "ts",
		`{"Path":"/w/a.css","Edits":[]}`:                    "css",
		`{"patchText":"*** Begin Patch\n*** Add File: a.go\n+x.py\n*** Update File: b.md\n*** End Patch"}`: "go,md",
		`"*** Begin Patch"`: "",
		``:                  "",
	} {
		if got := EditExts([]byte(args)); got != want {
			t.Errorf("EditExts(%s) = %q, want %q", args, got, want)
		}
	}
}
