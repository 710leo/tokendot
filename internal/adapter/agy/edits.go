package agy

import (
	"encoding/json"
	"strings"
)

// editLines counts the lines an editing call adds and removes, from its
// arguments: the whole file for write_file, the replaced and the new text for
// edit_file. Both are nil for a tool that names them differently. The text a
// written file had before is not recorded, so writing removes nothing.
func editLines(args []byte) (added, removed *int) {
	type edit struct{ Target, Replacement *string }
	var in struct {
		Content *string
		edit
		Edits []edit
	}
	if json.Unmarshal(args, &in) != nil {
		return nil, nil
	}
	if in.Content != nil {
		n := lineCount(*in.Content)
		return &n, new(int)
	}
	edits := append(in.Edits, in.edit)
	for _, e := range edits {
		if e.Target == nil || e.Replacement == nil {
			continue
		}
		a, r := diffLines(*e.Target, *e.Replacement)
		if added == nil {
			added, removed = new(int), new(int)
		}
		*added, *removed = *added+a, *removed+r
	}
	return added, removed
}

func lineCount(s string) int {
	n := strings.Count(s, "\n")
	if s != "" && !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// diffLines counts the lines that differ once the common start and end are
// taken off. An edit is one place in a file, so what is left between is what
// it changed.
func diffLines(old, new string) (added, removed int) {
	a, b := strings.SplitAfter(old, "\n"), strings.SplitAfter(new, "\n")
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	return lineCount(strings.Join(b, "")), lineCount(strings.Join(a, ""))
}
