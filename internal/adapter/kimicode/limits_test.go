package kimicode

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestParseLimitsUsages(t *testing.T) {
	body := `{
		"usage": {"limit":"100","used":"24","remaining":"76","resetTime":"2026-12-08T06:13:47.128621Z"},
		"limits": [{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"100","used":"9","remaining":"91","resetTime":"2026-12-01T14:13:47.128621Z"}}],
		"usages": {
			"limit_5h": {"used_ratio": 0.0879, "reset_time": "2026-12-01T14:13:46Z"},
			"limit_7d": {"used_ratio": 0.2351, "reset_time": "2026-12-08T06:13:46Z"}
		}
	}`
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC).UnixMilli()
	got, err := ParseLimits([]byte(body), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2: %+v", len(got), got)
	}
	r5 := got[0]
	if r5.Agent != model.AgentKimiCode || r5.Name != "limit_5h" || r5.WindowMinutes != 300 || math.Abs(r5.UsedPercent-8.79) > 1e-6 {
		t.Errorf("5h = %+v", r5)
	}
	if wantReset := time.Date(2026, 12, 1, 14, 13, 46, 0, time.UTC).UnixMilli(); r5.ResetsAt != wantReset {
		t.Errorf("5h resets = %d, want %d", r5.ResetsAt, wantReset)
	}
	r7 := got[1]
	if r7.Agent != model.AgentKimiCode || r7.Name != "limit_7d" || r7.WindowMinutes != 10080 || math.Abs(r7.UsedPercent-23.51) > 1e-6 {
		t.Errorf("7d = %+v", r7)
	}
}

func TestParseLimitsFallback(t *testing.T) {
	body := `{
		"usage": {"limit":"100","used":"40","remaining":"60","resetTime":"2026-12-08T06:13:47Z"},
		"limits": [{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"100","used":"15","remaining":"85","resetTime":"2026-12-01T14:13:47Z"}}]
	}`
	got, err := ParseLimits([]byte(body), 1700000000000)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "limit_5h" || got[0].UsedPercent != 15 || got[1].Name != "limit_7d" || got[1].UsedPercent != 40 {
		t.Fatalf("fallback limits = %+v", got)
	}
}

func TestReadLimitsFromHomeAndConfig(t *testing.T) {
	prev := defaultHTTPClient
	t.Cleanup(func() { defaultHTTPClient = prev })
	defaultHTTPClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != "https://kimi.example/coding/v1/usages" {
				t.Errorf("url = %q", r.URL.String())
			}
			if r.Header.Get("Authorization") != "Bearer test-token" {
				return &http.Response{StatusCode: http.StatusUnauthorized, Body: io.NopCloser(strings.NewReader("unauthorized"))}, nil
			}
			body := `{"usages":{"limit_5h":{"used_ratio":0.12,"reset_time":"2026-12-01T14:00:00Z"},"limit_7d":{"used_ratio":0.34,"reset_time":"2026-12-08T06:00:00Z"}}}`
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		}),
	}

	home := t.TempDir()
	t.Setenv("KIMI_CODE_HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "credentials"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "credentials", "kimi-code.json"), []byte(`{"access_token":"test-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := "[providers.\"managed:kimi-code\"]\ntype = \"kimi\"\nbase_url = \"https://kimi.example/coding/v1\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ReadLimits(context.Background(), Source().URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || math.Abs(got[0].UsedPercent-12) > 1e-6 || math.Abs(got[1].UsedPercent-34) > 1e-6 {
		t.Fatalf("ReadLimits = %+v", got)
	}
}

func TestSourceFollowsHomeAndConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KIMI_CODE_HOME", home)
	want := QuotaSource{
		Credentials: filepath.Join(home, "credentials", "kimi-code.json"),
		Config:      filepath.Join(home, "config.toml"),
		URL:         "https://api.kimi.com/coding/v1/usages",
		Snapshot:    filepath.Join(home, "statusline-quota.json"),
		HTTPS:       true,
		Default:     true,
	}
	if got := Source(); got != want {
		t.Fatalf("Source without config = %+v, want %+v", got, want)
	}
	for _, c := range []struct {
		base, url   string
		https, dflt bool
	}{
		{"https://kimi.example/coding/v1/", "https://kimi.example/coding/v1/usages", true, false},
		{"https://api.kimi.com/v2", "https://api.kimi.com/v2/usages", true, true},
		{"http://api.kimi.com/coding/v1", "http://api.kimi.com/coding/v1/usages", false, false},
		{"api.kimi.com/coding/v1", "api.kimi.com/coding/v1/usages", false, false},
	} {
		cfg := "[providers.\"managed:kimi-code\"]\nbase_url = \"" + c.base + "\"\n"
		if err := os.WriteFile(want.Config, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := Source(); got.URL != c.url || got.HTTPS != c.https || got.Default != c.dflt {
			t.Errorf("base_url %q: Source = %+v", c.base, got)
		}
	}
}

func TestReadLimitsSendsTheTokenOnlyOverHTTPS(t *testing.T) {
	prev := defaultHTTPClient
	t.Cleanup(func() { defaultHTTPClient = prev })
	var sent []string
	defaultHTTPClient = &http.Client{
		CheckRedirect: sameHTTPSHost,
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			sent = append(sent, r.URL.String()+" "+r.Header.Get("Authorization"))
			if r.URL.Host == "kimi.example" {
				h := http.Header{"Location": []string{"https://elsewhere.example/usages"}}
				return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		}),
	}
	home := t.TempDir()
	t.Setenv("KIMI_CODE_HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "credentials"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "credentials", "kimi-code.json"), []byte(`{"access_token":"test-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := ReadLimits(context.Background(), "http://api.kimi.com/coding/v1/usages"); !errors.Is(err, ErrNotHTTPS) {
		t.Errorf("plain HTTP: err = %v, want ErrNotHTTPS", err)
	}
	if len(sent) != 0 {
		t.Fatalf("sent %v to a plain HTTP address", sent)
	}
	// A redirect to another host is not followed with the token.
	if _, err := ReadLimits(context.Background(), "https://kimi.example/coding/v1/usages"); err == nil {
		t.Error("redirect to another host: no error")
	}
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "https://kimi.example/") {
		t.Errorf("requests = %v, want only the first one", sent)
	}
}

func TestReadStatuslineQuota(t *testing.T) {
	p := filepath.Join(t.TempDir(), "statusline-quota.json")
	if err := os.WriteFile(p, []byte(`{"usages":{"limit_5h":{"used_ratio":0.5,"reset_time":"2026-12-01T14:00:00Z"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, mtime, err := ReadStatuslineQuota(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].TS != mtime || got[0].UsedPercent != 50 {
		t.Fatalf("ReadStatuslineQuota = %+v, mtime=%d", got, mtime)
	}
}
