package claudecode

import (
	"bytes"
	"encoding/json"
)

// topFields are the top-level string fields every line contributes to the
// session, whatever its type. scanTop finds them without decoding the rest of
// the line, which matters because api-request-blob lines run to megabytes and
// in assistant lines "type" comes after the large "message" object.
type topFields struct {
	Type       string
	Timestamp  string
	Cwd        string
	Entrypoint string
	Version    string
	// ToolUseResult is the raw value of a user line's toolUseResult. It points
	// into the line, so it is only valid while the line is handled; reading it
	// from here saves copying a Read result of megabytes for every line.
	ToolUseResult []byte
}

func (f *topFields) slot(key []byte) *string {
	switch string(key) {
	case "type":
		return &f.Type
	case "timestamp":
		return &f.Timestamp
	case "cwd":
		return &f.Cwd
	case "entrypoint":
		return &f.Entrypoint
	case "version":
		return &f.Version
	}
	return nil
}

// scanTop walks the keys of the top-level JSON object in b, skipping values
// structurally. It is not a validator: lines of handled types are decoded with
// encoding/json afterwards, which rejects what this lets through. It returns
// false when b is not shaped like a JSON object.
func scanTop(b []byte) (topFields, bool) {
	var f topFields
	i := skipWS(b, 0)
	if i >= len(b) || b[i] != '{' {
		return f, false
	}
	i = skipWS(b, i+1)
	if i < len(b) && b[i] == '}' {
		return f, skipWS(b, i+1) == len(b)
	}
	for {
		if i >= len(b) || b[i] != '"' {
			return f, false
		}
		end, ok := stringEnd(b, i)
		if !ok {
			return f, false
		}
		key := b[i+1 : end-1]
		i = skipWS(b, end)
		if i >= len(b) || b[i] != ':' {
			return f, false
		}
		start := skipWS(b, i+1)
		i, ok = skipValue(b, start)
		if !ok {
			return f, false
		}
		if s := f.slot(key); s != nil && b[start] == '"' {
			*s = unquote(b[start:i])
		} else if string(key) == "toolUseResult" {
			f.ToolUseResult = b[start:i]
		}
		i = skipWS(b, i)
		if i >= len(b) {
			return f, false
		}
		switch b[i] {
		case ',':
			i = skipWS(b, i+1)
		case '}':
			return f, skipWS(b, i+1) == len(b)
		default:
			return f, false
		}
	}
}

func skipWS(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

// stringEnd returns the index just past the string that opens at b[i]. It
// jumps from quote to quote, so long strings cost little.
func stringEnd(b []byte, i int) (int, bool) {
	j := i + 1
	for {
		q := bytes.IndexByte(b[j:], '"')
		if q < 0 {
			return 0, false
		}
		q += j
		n := 0
		for k := q - 1; k > i && b[k] == '\\'; k-- {
			n++
		}
		if n%2 == 0 {
			return q + 1, true
		}
		j = q + 1
	}
}

func skipValue(b []byte, i int) (int, bool) {
	if i >= len(b) {
		return 0, false
	}
	switch b[i] {
	case '"':
		end, ok := stringEnd(b, i)
		return end, ok
	case '{', '[':
		depth := 0
		for j := i; j < len(b); {
			switch b[j] {
			case '"':
				end, ok := stringEnd(b, j)
				if !ok {
					return 0, false
				}
				j = end
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return j + 1, true
				}
			}
			j++
		}
		return 0, false
	default:
		j := i
		for j < len(b) {
			switch b[j] {
			case ',', '}', ']', ' ', '\t', '\r', '\n':
				return j, j > i
			}
			j++
		}
		return j, j > i
	}
}

func unquote(raw []byte) string {
	inner := raw[1 : len(raw)-1]
	if bytes.IndexByte(inner, '\\') < 0 {
		return string(inner)
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}
