package agy

import "testing"

func TestEditLines(t *testing.T) {
	for _, c := range []struct {
		args           string
		added, removed int
	}{
		{`{"Path":"/a.go","Content":"a\nb\n","Overwrite":true}`, 2, 0},
		{`{"Path":"/a.go","Target":"a\nb\nc\n","Replacement":"a\nx\ny\nc\n"}`, 2, 1},
		{`{"Path":"/a.go","Edits":[{"Target":"a","Replacement":"b"},{"Target":"c\n","Replacement":""}]}`, 1, 2},
	} {
		a, r := editLines([]byte(c.args))
		if a == nil || *a != c.added || *r != c.removed {
			t.Errorf("%s: added %v, removed %v", c.args, a, r)
		}
	}
	for _, args := range []string{`{"Path":"/a.go"}`, `[]`, ``} {
		if a, r := editLines([]byte(args)); a != nil || r != nil {
			t.Errorf("%s: counted", args)
		}
	}
}
