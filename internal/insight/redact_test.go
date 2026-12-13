package insight

import (
	"context"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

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
	p, err := e.Preview(context.Background(), "UTC", "")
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
