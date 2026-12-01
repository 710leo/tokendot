package codex

import (
	"bytes"
	"math"
	"strconv"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// header is what every line needs: the envelope fields and the payload type.
// Reading it walks the line without decoding the payload, so the large
// message, reasoning and compaction lines cost one pass and no allocations.
type header struct {
	typ     string
	ptype   string // payload.type, when the payload is an object
	role    string // payload.role, for response_item messages
	ts      int64
	hasTS   bool
	ordinal string // raw JSON number
	payload []byte
}

// eventKey identifies a line within its file for IDs built from the
// ordinal. Lines without one fall back to their byte offset.
func (h *header) eventKey(off int64) string {
	if h.ordinal != "" {
		return h.ordinal
	}
	return "@" + strconv.FormatInt(off, 10)
}

// readHeader reads the envelope of a line that valid accepted. It
// returns false when the line is not a JSON object.
func readHeader(b []byte) (header, bool) {
	var h header
	ok := members(b, func(key, val []byte) {
		switch string(key) {
		case "type":
			h.typ = stringValue(val)
		case "timestamp":
			h.ts, h.hasTS = 0, false
			if s := stringValue(val); s != "" {
				if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
					h.ts, h.hasTS = roundMS(t), true
				}
			}
		case "ordinal":
			h.ordinal = ""
			if len(val) > 0 && (val[0] == '-' || val[0] >= '0' && val[0] <= '9') {
				h.ordinal = string(val)
			}
		case "payload":
			h.payload = val
		}
	})
	if !ok {
		return h, false
	}
	if len(h.payload) > 0 && h.payload[0] == '{' {
		members(h.payload, func(key, val []byte) {
			switch string(key) {
			case "type":
				h.ptype = stringValue(val)
			case "role":
				h.role = stringValue(val)
			}
		})
	}
	return h, true
}

// roundMS rounds to the nearest millisecond, as the reference does.
func roundMS(t time.Time) int64 {
	ns := t.UnixNano()
	ms := ns / 1e6
	if rem := ns % 1e6; rem >= 5e5 {
		ms++
	} else if rem <= -5e5 {
		ms--
	}
	return ms
}

// members calls fn for each member of the object in b, in order. b must be
// valid JSON; fn receives the unescaped key and the raw value.
func members(b []byte, fn func(key, val []byte)) bool {
	i := skipSpace(b, 0)
	if i >= len(b) || b[i] != '{' {
		return false
	}
	i = skipSpace(b, i+1)
	if i < len(b) && b[i] == '}' {
		return true
	}
	for i < len(b) {
		end := skipString(b, i)
		key := b[i+1 : end-1]
		if bytes.IndexByte(key, '\\') >= 0 {
			key = []byte(unquote(b[i:end]))
		}
		i = skipSpace(b, end) + 1 // the colon
		i = skipSpace(b, i)
		vend := skipValue(b, i)
		fn(key, b[i:vend])
		i = skipSpace(b, vend)
		if i >= len(b) || b[i] != ',' {
			return true
		}
		i = skipSpace(b, i+1)
	}
	return true
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

// skipString returns the index just past the string starting at b[i].
func skipString(b []byte, i int) int {
	j := i + 1
	for {
		k := bytes.IndexByte(b[j:], '"')
		if k < 0 {
			return len(b)
		}
		q := j + k
		n := 0
		for p := q - 1; p > i && b[p] == '\\'; p-- {
			n++
		}
		if n%2 == 0 {
			return q + 1
		}
		j = q + 1
	}
}

// skipValue returns the index just past the value starting at b[i].
func skipValue(b []byte, i int) int {
	if i >= len(b) {
		return i
	}
	switch b[i] {
	case '"':
		return skipString(b, i)
	case '{', '[':
		depth := 0
		for j := i; j < len(b); {
			switch b[j] {
			case '"':
				j = skipString(b, j)
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return j + 1
				}
			}
			j++
		}
		return len(b)
	}
	j := i
	for j < len(b) {
		switch b[j] {
		case ',', '}', ']', ' ', '\t', '\n', '\r':
			return j
		}
		j++
	}
	return j
}

// stringValue returns the string a raw JSON value holds, or "" when it is not
// a string.
func stringValue(val []byte) string {
	if len(val) < 2 || val[0] != '"' {
		return ""
	}
	return unquote(val)
}

// intValue returns the integer a raw JSON value holds. Like decoding into an
// int64, it rejects fractions, exponents and any other type.
func intValue(val []byte) (int64, bool) {
	n, err := strconv.ParseInt(string(val), 10, 64)
	return n, err == nil
}

// floatValue returns the finite number a raw JSON value holds.
func floatValue(val []byte) (float64, bool) {
	if len(val) == 0 || (val[0] != '-' && (val[0] < '0' || val[0] > '9')) {
		return 0, false
	}
	f, err := strconv.ParseFloat(string(val), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// unquote decodes a JSON string token that valid accepted. Invalid surrogates
// and invalid UTF-8 become U+FFFD, as encoding/json does.
func unquote(tok []byte) string {
	s := tok[1 : len(tok)-1]
	i := bytes.IndexByte(s, '\\')
	if i < 0 {
		return validUTF8(s)
	}
	buf := make([]byte, 0, len(s))
	for {
		buf = append(buf, s[:i]...)
		s = s[i:]
		if len(s) < 2 {
			break
		}
		switch c := s[1]; c {
		case 'b':
			buf, s = append(buf, '\b'), s[2:]
		case 'f':
			buf, s = append(buf, '\f'), s[2:]
		case 'n':
			buf, s = append(buf, '\n'), s[2:]
		case 'r':
			buf, s = append(buf, '\r'), s[2:]
		case 't':
			buf, s = append(buf, '\t'), s[2:]
		case 'u':
			r := hex4(s[2:])
			s = s[6:]
			if utf16.IsSurrogate(r) {
				dec := utf8.RuneError
				if len(s) >= 6 && s[0] == '\\' && s[1] == 'u' {
					if d := utf16.DecodeRune(r, hex4(s[2:])); d != utf8.RuneError {
						dec, s = d, s[6:]
					}
				}
				r = dec
			}
			buf = utf8.AppendRune(buf, r)
		default: // '"', '\\', '/'
			buf, s = append(buf, c), s[2:]
		}
		if i = bytes.IndexByte(s, '\\'); i < 0 {
			buf = append(buf, s...)
			break
		}
	}
	return validUTF8(buf)
}

// validUTF8 replaces each invalid byte with U+FFFD, as encoding/json does.
// Character counts depend on it.
func validUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	out := make([]byte, 0, len(b)+8)
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		out = utf8.AppendRune(out, r)
		b = b[n:]
	}
	return string(out)
}

func hex4(b []byte) rune {
	if len(b) < 4 {
		return utf8.RuneError
	}
	var r rune
	for _, c := range b[:4] {
		r = r<<4 | hexVal(c)
	}
	return r
}

// elements calls fn for each element of the array in b, which must be valid.
func elements(b []byte, fn func(val []byte)) {
	i := skipSpace(b, 0)
	if i >= len(b) || b[i] != '[' {
		return
	}
	i = skipSpace(b, i+1)
	if i < len(b) && b[i] == ']' {
		return
	}
	for i < len(b) {
		end := skipValue(b, i)
		fn(b[i:end])
		i = skipSpace(b, end)
		if i >= len(b) || b[i] != ',' {
			return
		}
		i = skipSpace(b, i+1)
	}
}

func trimSpace(b []byte) []byte {
	return bytes.TrimSpace(b)
}
