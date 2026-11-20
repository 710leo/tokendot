package codex

import (
	"bytes"
	"encoding/json"
	"testing"
)

func validCases(t *testing.T) [][]byte {
	cases := [][]byte{
		[]byte(``), []byte(` `), []byte(`{}`), []byte(`[]`), []byte(`{"a":1}`), []byte(`{"a":1,}`),
		[]byte(`[1,]`), []byte(`{"a" 1}`), []byte(`{"a":01}`), []byte(`{"a":-0.5e+3}`), []byte(`{"a":1.}`),
		[]byte(`{"a":.5}`), []byte(`{"a":-}`), []byte(`{"a":1e}`), []byte(`{"a":tru}`), []byte(`{"a":nul}`),
		[]byte(`{"a":"\u00e9\ud83d\ude00"}`), []byte(`{"a":"\u12"}`), []byte(`{"a":"\x"}`), []byte("{\"a\":\"\t\"}"),
		[]byte(`{"a":"\/\b\f\n\r\t\"\\"}`), []byte(`{"a":[{"b":[null,true,false]}]} `), []byte(`{"a":1} x`),
		[]byte(`{"a":1}{}`), []byte(`"s"`), []byte(`12`), []byte(`{1:2}`), []byte("{\"a\":\"\xff\xfe\"}"),
		[]byte(`{"a":"x\\"}`), []byte(`{"a":"x\\\"}`), []byte("{\"a\":1}\r\n"),
	}
	for _, rel := range codexFixtures(t) {
		for _, line := range bytes.SplitAfter(readFixture(t, rel), []byte("\n")) {
			cases = append(cases, line)
			// Truncations land inside strings, numbers, escapes and literals.
			for i := 1; i < len(line); i += 1 + len(line)/40 {
				cases = append(cases, line[:i])
			}
		}
	}
	return cases
}

func TestValidMatchesEncodingJSON(t *testing.T) {
	for _, c := range validCases(t) {
		if got, want := valid(c), json.Valid(c); got != want {
			t.Errorf("valid(%.80q) = %v, json.Valid = %v", c, got, want)
		}
	}
}

func TestUnquoteMatchesEncodingJSON(t *testing.T) {
	for _, s := range []string{
		`""`, `"plain"`, `"a\nb"`, `"\u00e9"`, `"\ud83d\ude00"`, `"\ud83d"`, `"\ud83dx"`, `"\ud83d\u0041"`,
		`"\ude00\ud83d"`, `"\/\b\f\r\t\"\\"`, `"tail\\"`, "\"\xff\"",
	} {
		var want string
		if err := json.Unmarshal([]byte(s), &want); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if got := unquote([]byte(s)); got != want {
			t.Errorf("unquote(%s) = %q, want %q", s, got, want)
		}
	}
}
