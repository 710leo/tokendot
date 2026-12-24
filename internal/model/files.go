package model

import (
	"encoding/json"
	"slices"
	"strings"
)

// maxExt is the longest file extension worth keeping; anything longer is part
// of a name.
const maxExt = 10

// FileExts returns the distinct extensions of the files named, in lower case,
// sorted and joined by commas: "go,ts". It is what TokenDot keeps of the files
// a tool call changed, to tell the language of the work. A name without an
// extension counts as none.
func FileExts(paths ...string) string {
	var out []string
	for _, p := range paths {
		if e := fileExt(p); e != "" && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	slices.Sort(out)
	return strings.Join(out, ",")
}

func fileExt(path string) string {
	// Session files hold the paths of the system they were written on.
	name := path[strings.LastIndexAny(path, `/\`)+1:]
	i := strings.LastIndexByte(name, '.')
	if i <= 0 || len(name)-i-1 > maxExt || i == len(name)-1 {
		return "" // ".gitignore" is a name, not an extension
	}
	ext := strings.ToLower(name[i+1:])
	for _, c := range []byte(ext) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return ""
		}
	}
	return ext
}

// pathKeys are the names the agents' editing tools give the argument that
// holds the file, in lower case and without underscores.
var pathKeys = []string{"filepath", "path", "notebookpath", "targetfile"}

// EditExts returns the extensions, as FileExts does, of the files an editing
// tool call names in its arguments, a JSON object: in a member for the path,
// or in the headers of a patch.
func EditExts(args []byte) string {
	var in map[string]json.RawMessage
	if json.Unmarshal(args, &in) != nil {
		return ""
	}
	var paths []string
	for k, v := range in {
		var s string
		if len(v) == 0 || v[0] != '"' || json.Unmarshal(v, &s) != nil {
			continue
		}
		if slices.Contains(pathKeys, strings.ReplaceAll(strings.ToLower(k), "_", "")) {
			paths = append(paths, s)
		} else if strings.HasPrefix(strings.TrimSpace(s), "*** Begin Patch") {
			paths = append(paths, PatchFiles(s)...)
		}
	}
	return FileExts(paths...)
}

// PatchFiles returns the files named by the headers of a patch in the
// apply_patch format.
func PatchFiles(patch string) []string {
	var out []string
	for line := range strings.Lines(patch) {
		for _, h := range []string{"*** Add File: ", "*** Update File: ", "*** Delete File: "} {
			if f, ok := strings.CutPrefix(line, h); ok {
				out = append(out, strings.TrimSpace(f))
			}
		}
	}
	return out
}
