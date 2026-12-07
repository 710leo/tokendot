package claudecode

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

func TestCanon(t *testing.T) {
	bs := "\\"
	cases := []struct {
		in, want string
		image    int
	}{
		{`{"b":1, "a":{"d":[1, 2],"c":"x\"y"}}`, `{"a":{"c":"x\"y","d":[1,2]},"b":1}`, 0},
		{` [ true , null , -1.5e3 , "" , {} , [] ] `, `[true,null,-1.5e3,"",{},[]]`, 0},
		// Strings are copied as written, escapes included.
		{`{"k":"` + bs + `u00e9 é ` + bs + `n"}`, `{"k":"` + bs + `u00e9 é ` + bs + `n"}`, 0},
		// An image block counts whole, nested in a tool result too.
		{`[{"type":"tool_result","content":[{"type":"image","source":{"data":"AA"}}]}]`,
			`[{"content":[{"source":{"data":"AA"},"type":"image"}],"type":"tool_result"}]`, len(`{"source":{"data":"AA"},"type":"image"}`)},
		{`{"type":"image"}`, `{"type":"image"}`, len(`{"type":"image"}`)},
		{`{"type":"text","text":"image"}`, `{"text":"image","type":"text"}`, 0},
	}
	for _, c := range cases {
		got, img, ok := canon(nil, []byte(c.in))
		if !ok || string(got) != c.want || img != int64(c.image) {
			t.Errorf("canon(%s) = %s, %d, %v; want %s, %d", c.in, got, img, ok, c.want, c.image)
		}
	}
	for _, bad := range []string{`{"a":}`, `{"a":1`, `[1,]`, `{} x`, `{"a" 1}`, `]`, ``, `{1:2}`} {
		if _, _, ok := canon(nil, []byte(bad)); ok {
			t.Errorf("canon(%q) accepted", bad)
		}
	}
}

func TestField(t *testing.T) {
	b := []byte(`{"type":"api-request-blob", "hash":"h1","message":{"role":"user","content":[1]}}`)
	if v, ok := field(b, "message"); !ok || string(v) != `{"role":"user","content":[1]}` {
		t.Errorf("message = %s, %v", v, ok)
	}
	if v, ok := field(b, "hash"); !ok || string(v) != `"h1"` {
		t.Errorf("hash = %s, %v", v, ok)
	}
	if _, ok := field(b, "missing"); ok {
		t.Error("found a missing key")
	}
}

// Messages of the request-body test, in the canonical form Claude Code hashes.
const (
	bodyShape     = `{"system":[{"text":"sys","type":"text"}],"tools":[{"input_schema":{"type":"object"},"name":"Read"}]}`
	bodyPrompt    = `{"content":"hello","role":"user"}`
	bodyPromptB   = `{"content":[{"text":"hello","type":"text"}],"role":"user"}`
	bodyReply     = `{"content":[{"text":"let me look","type":"text"},{"id":"t1","input":{"file_path":"/a.png"},"name":"Read","type":"tool_use"}],"role":"assistant"}`
	bodyImage     = `{"source":{"data":"QUJD","media_type":"image/png","type":"base64"},"type":"image"}`
	bodyResult    = `{"content":[{"content":[` + bodyImage + `],"tool_use_id":"t1","type":"tool_result"}],"role":"user"}`
	bodyReminder  = `{"content":[{"text":"reminder","type":"text"}],"role":"user"}`
	bodyReqFirst  = "cc:msg_1:req_1"
	bodyReqSecond = "cc:msg_2:req_2"
)

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// bodySession is a session of two requests as Claude Code records it; edit
// changes the second api-request line.
func bodySession(edit func(string) string) []byte {
	ts := func(s int) string { return `"timestamp":"2026-11-01T10:00:0` + string(rune('0'+s)) + `.000Z"` }
	second := `{"type":"api-request","id":"r2",` + ts(4) + `,"base":"r1","keep":1,"tail":["` + sha(bodyReply) + `","` + sha(bodyResult) + `","` + sha(bodyReminder) + `"],"shapeHash":"s1"}`
	if edit != nil {
		second = edit(second)
	}
	return lines(
		`{"parentUuid":null,"message":{"role":"user","content":"hello"},"type":"user","uuid":"u1",`+ts(0)+`,"cwd":"/w","entrypoint":"cli","version":"2.1.0","origin":{"kind":"human"}}`,
		`{"type":"api-request-shape","shapeHash":"s1",`+ts(0)+`,"shape":{"tools":[{"name":"Read","input_schema":{"type":"object"}}],"system":[{"type":"text","text":"sys"}]}}`,
		`{"type":"api-request","id":"r1",`+ts(1)+`,"keep":0,"tail":["`+sha(bodyPromptB)+`"],"shapeHash":"s1"}`,
		`{"message":{"id":"msg_1","model":"claude-opus-5-5","stop_reason":null,"content":[{"type":"text","text":"let me look"}],"usage":{"input_tokens":3,"output_tokens":5}},"requestId":"req_1","requestRef":"r1","type":"assistant","uuid":"a1",`+ts(2)+`}`,
		`{"message":{"id":"msg_1","model":"claude-opus-5-5","stop_reason":"tool_use","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/a.png"}}],"usage":{"input_tokens":3,"output_tokens":5}},"requestId":"req_1","requestRef":"r1","type":"assistant","uuid":"a2",`+ts(2)+`}`,
		// A copy of a line already seen adds nothing.
		`{"message":{"id":"msg_1","model":"claude-opus-5-5","stop_reason":"tool_use","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/a.png"}}],"usage":{"input_tokens":3,"output_tokens":5}},"requestId":"req_1","requestRef":"r1","type":"assistant","uuid":"a2",`+ts(2)+`}`,
		`{"parentUuid":"a2","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"QUJD"}}]}]},"type":"user","uuid":"u2",`+ts(3)+`}`,
		`{"type":"api-request-blob","sessionId":"s","hash":"`+sha(bodyReminder)+`","message":{"content":[{"text":"reminder","type":"text"}],"role":"user"}}`,
		second,
		`{"message":{"id":"msg_2","model":"claude-opus-5-5","stop_reason":"end_turn","content":[{"type":"text","text":"done"}],"usage":{"input_tokens":3,"output_tokens":5}},"requestId":"req_2","requestRef":"r2","type":"assistant","uuid":"a3",`+ts(5)+`}`,
	)
}

func bodyOf(t *testing.T, b []byte) map[string]model.Request {
	t.Helper()
	recs, _ := parseBytes(t, "/x/projects/p/s1.jsonl", b, 0)
	out := map[string]model.Request{}
	for _, r := range recs {
		if q, ok := r.(model.Request); ok {
			out[q.ID] = q
		}
	}
	if len(out) != 2 {
		t.Fatalf("requests = %v", out)
	}
	return out
}

func TestRequestBodies(t *testing.T) {
	first := int64(len(bodyShape) + len(bodyPromptB))
	second := int64(len(bodyShape) + len(bodyPromptB) + len(bodyReply) + len(bodyResult) + len(bodyReminder))
	image := int64(len(bodyImage))
	check := func(t *testing.T, q model.Request, bytes, img int64) {
		t.Helper()
		if q.BodyBytes == nil || *q.BodyBytes != bytes || q.ImageBytes == nil || *q.ImageBytes != img {
			t.Errorf("%s: body %v image %v, want %d %d", q.ID, deref(q.BodyBytes), deref(q.ImageBytes), bytes, img)
		}
	}
	none := func(t *testing.T, q model.Request) {
		t.Helper()
		if q.BodyBytes != nil || q.ImageBytes != nil {
			t.Errorf("%s: body %d image %d, want none", q.ID, deref(q.BodyBytes), deref(q.ImageBytes))
		}
	}

	t.Run("rebuilt", func(t *testing.T) {
		got := bodyOf(t, bodySession(nil))
		check(t, got[bodyReqFirst], first, 0)
		check(t, got[bodyReqSecond], second, image)
	})
	t.Run("string content as written", func(t *testing.T) {
		b := strings.Replace(string(bodySession(nil)), sha(bodyPromptB), sha(bodyPrompt), 1)
		got := bodyOf(t, []byte(b))
		check(t, got[bodyReqFirst], int64(len(bodyShape)+len(bodyPrompt)), 0)
	})
	for name, edit := range map[string]func(string) string{
		"continues another request":  func(s string) string { return strings.Replace(s, `"base":"r1"`, `"base":"r0"`, 1) },
		"keeps more than there were": func(s string) string { return strings.Replace(s, `"keep":1`, `"keep":2`, 1) },
		"unknown shape":              func(s string) string { return strings.Replace(s, `"shapeHash":"s1"`, `"shapeHash":"s9"`, 1) },
		"cut messages": func(s string) string {
			return strings.Replace(s, `"shapeHash"`, `"cut":{"kind":"x","messages":[{}]},"shapeHash"`, 1)
		},
		"no keep": func(s string) string { return strings.Replace(s, `"keep":1,`, ``, 1) },
	} {
		t.Run(name, func(t *testing.T) {
			got := bodyOf(t, bodySession(edit))
			check(t, got[bodyReqFirst], first, 0)
			none(t, got[bodyReqSecond])
		})
	}
	t.Run("empty cut", func(t *testing.T) {
		got := bodyOf(t, bodySession(func(s string) string {
			return strings.Replace(s, `"shapeHash"`, `"cut":{"kind":"tool-mark-address","messages":[]},"shapeHash"`, 1)
		}))
		check(t, got[bodyReqSecond], second, image)
	})
	t.Run("too many unknown messages", func(t *testing.T) {
		// One of five references is unknown, more than the share allowed:
		// no body of the file is kept.
		got := bodyOf(t, bodySession(func(s string) string { return strings.Replace(s, sha(bodyReminder), sha("unknown"), 1) }))
		none(t, got[bodyReqFirst])
		none(t, got[bodyReqSecond])
	})
}

func deref(p *int64) int64 {
	if p == nil {
		return -1
	}
	return *p
}
