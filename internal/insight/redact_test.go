package insight

import (
	"context"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

func TestRedact(t *testing.T) {
	cases := []struct{ in, want string }{
		{"use sk-ant-api03-AbCdEfGh12345678_xyz now", "use [redacted] now"},
		{"key=sk-proj-abcdefghijklmnopqrstu", "key=[redacted]"},
		{"ghp_abcdefghijklmnopqrstuvwxyz0123456789 and gho_ABCDEFGHIJKLMNOPQRST1234", "[redacted] and [redacted]"},
		{"slack xoxb-1234567890-abcdefghij", "slack [redacted]"},
		{"aws AKIAIOSFODNN7EXAMPLE.", "aws [redacted]."},
		{"-----BEGIN RSA PRIVATE KEY-----\nMIIEow\nabc\n-----END RSA PRIVATE KEY-----\nafter", "[redacted]\nafter"},
		{"cut off -----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk", "cut off [redacted]"},
		{"clone https://alice:s3cr3t@github.com/x/y.git", "clone https://[redacted]@github.com/x/y.git"},
		{"postgres://admin:pw@db:5432/app", "postgres://[redacted]@db:5432/app"},
		{"password=hunter2 next", "password=[redacted] next"},
		{"passwd: letmein", "passwd: [redacted]"},
		{`secret = "abc123"`, `secret = "[redacted]"`},
		{"token:abc.def", "token:[redacted]"},
		{"api_key=xyz; apikey: qqq", "api_key=[redacted]; apikey: [redacted]"},
		{`{"DB_PASSWORD": "pw1", "access_token": "t0k"}`, `{"DB_PASSWORD": "[redacted]", "access_token": "[redacted]"}`},
		{"Authorization: Bearer eyJhbGciOi.payload.sig", "Authorization: [redacted]"},
		{"curl -H 'authorization: basic dXNlcjpwYXNz'", "curl -H 'authorization: [redacted]'"},
	}
	for _, c := range cases {
		got, n := redact(c.in)
		if got != c.want {
			t.Errorf("redact(%q) = %q, want %q", c.in, got, c.want)
		}
		if want := strings.Count(c.want, redactedMark); n != want {
			t.Errorf("redact(%q) counted %d, want %d", c.in, n, want)
		}
	}

	// A value masked by an earlier pattern is not counted twice.
	if got, n := redact("token: sk-abcdefghijklmnopqrstuvwx"); got != "token: [redacted]" || n != 1 {
		t.Errorf("double: %q %d", got, n)
	}
	if got, n := redact("Authorization: Bearer sk-abcdefghijklmnopqrstuvwx"); n != 1 || strings.Contains(got, "sk-") {
		t.Errorf("bearer: %q %d", got, n)
	}

	normal := []string{
		"Please fix the failing test in internal/store/query.go",
		"max_tokens: 4096 and input tokens: 1200",
		"the token budget is too small; rotate the secret later",
		"reset password flow for https://example.com/login?next=/home",
		"sk-short is not a key, nor is task-1234567890abcdefgh",
		"报错：panic: runtime error, 密码重置",
		"AKIA is a prefix; AKIAshort",
	}
	for _, s := range normal {
		if got, n := redact(s); got != s || n != 0 {
			t.Errorf("redact(%q) = %q, %d; want untouched", s, got, n)
		}
	}
}

func TestRedactedDigestIsWhatIsSent(t *testing.T) {
	f := newFixture(t)
	id := "claude-code:sec"
	file := f.writeCC("sec", []ccTurn{
		{uuid: "u1", prompt: "deploy with password=hunter2 and key sk-ant-abcdefghijklmnopqrst", last: "used token=zzz999"},
		{uuid: "u2", prompt: "thanks"},
	})
	f.session(id, model.AgentClaudeCode, "", 0, day(18, 10, 0), day(18, 11, 0), file)
	f.turn("cc:t:u1", id, day(18, 10, 0), 1000, "human", "completed")
	f.turn("cc:t:u2", id, day(18, 10, 5), 1000, "human", "completed")
	for _, r := range []string{"r1", "r2", "r3"} {
		f.request(r, id, day(18, 10, 1), "human", "message", 0, "")
	}
	r := newFakeRunner()
	e := newEngine(t, f, r, nil)
	p, err := e.Preview(context.Background(), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	if p.Redacted != 3 || strings.Contains(p.Digest, "hunter2") || strings.Contains(p.Digest, "zzz999") || strings.Contains(p.Digest, "sk-ant") {
		t.Fatalf("preview %d:\n%s", p.Redacted, p.Digest)
	}
	runToEnd(t, e, "en")
	calls := r.reviewCalls()
	if len(calls) != 1 || !strings.Contains(calls[0].prompt, p.Digest) || strings.Contains(calls[0].prompt, "hunter2") {
		t.Fatalf("sent:\n%s", calls[0].prompt)
	}
}
