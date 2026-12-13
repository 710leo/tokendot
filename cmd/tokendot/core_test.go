package main

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/api"
	"github.com/710leo/tokendot/internal/model"
)

// liteLLMWithoutKimiCodeNames is a downloaded price list that, like the real
// one, prices kimi-k3 but none of the Kimi Code names added to the built-in
// list by hand.
const liteLLMWithoutKimiCodeNames = `{
  "moonshot/kimi-k3": {"litellm_provider": "moonshot", "mode": "chat",
    "input_cost_per_token": 4e-06, "output_cost_per_token": 2e-05, "cache_read_input_token_cost": 4e-07},
  "gpt-x": {"litellm_provider": "openai", "mode": "chat", "input_cost_per_token": 1e-06, "output_cost_per_token": 1e-06}
}`

var kimiCodeNames = []string{"k3-256k", "kimi-for-coding", "kimi-for-coding-highspeed", "kimi-k2-0905-preview", "kimi-k2-thinking", "kimi-k2-turbo-preview"}

func openTestCore(t *testing.T, dir string) *core {
	t.Helper()
	c, err := openCore(context.Background(), dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// costs returns each request's stored cost by model, nil when unpriced.
func costs(t *testing.T, c *core) map[string]*float64 {
	t.Helper()
	rows, err := c.store.Reader().Query(`SELECT model, cost_usd FROM requests`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]*float64{}
	for rows.Next() {
		var m string
		var v sql.NullFloat64
		if err := rows.Scan(&m, &v); err != nil {
			t.Fatal(err)
		}
		if v.Valid {
			out[m] = &v.Float64
		} else {
			out[m] = nil
		}
	}
	return out
}

func TestRefreshedPricesKeepBuiltinNamesAcrossRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	c := openTestCore(t, dir)
	start := time.Now().Add(-time.Hour)
	sess := model.Session{ID: "kimi:test", Agent: model.AgentKimiCode, StartedAt: start.UnixMilli(), LastAt: start.UnixMilli()}
	var reqs []model.Request
	for i, name := range append(kimiCodeNames, "k3") {
		r := model.Request{
			ID: sess.ID + ":" + name, SessionID: sess.ID, Agent: sess.Agent, TS: start.Add(time.Duration(i) * time.Second).UnixMilli(),
			Model: name, Origin: model.OriginHuman, Kind: model.KindMessage, InputTokens: 100_000, OutputTokens: 1_000,
		}
		r.CostUSD = c.prices.Cost(r)
		reqs = append(reqs, r)
	}
	if err := c.store.RecordRequests(ctx, sess, reqs); err != nil {
		t.Fatal(err)
	}
	before := costs(t, c)
	for _, name := range kimiCodeNames {
		if before[name] == nil || *before[name] <= 0 {
			t.Fatalf("%s: cost %v before refresh, want a positive cost", name, before[name])
		}
	}
	if fp, _, _ := c.store.Setting(ctx, api.PriceFingerprintSetting); fp != c.prices.Fingerprint() {
		t.Errorf("first start recorded fingerprint %q, want %q", fp, c.prices.Fingerprint())
	}
	c.close()

	// The user downloaded a list that lacks the Kimi Code names; the next
	// start loads it and reprices.
	if err := os.WriteFile(c.refreshedPricesPath(), []byte(liteLLMWithoutKimiCodeNames), 0o600); err != nil {
		t.Fatal(err)
	}
	c = openTestCore(t, dir)
	defer c.close()
	after := costs(t, c)
	for _, name := range kimiCodeNames {
		if after[name] == nil || *after[name] != *before[name] {
			t.Errorf("%s: cost %v after refresh, want the built-in %v", name, after[name], *before[name])
		}
	}
	// k3 is priced by the downloaded kimi-k3: 100k*4 + 1k*20 per million.
	if got := after["k3"]; got == nil || *got != 0.42 {
		t.Errorf("k3: cost %v after refresh, want 0.42 from the downloaded kimi-k3", got)
	}
	if fp, _, _ := c.store.Setting(ctx, api.PriceFingerprintSetting); fp != c.prices.Fingerprint() {
		t.Errorf("fingerprint after the repricing start = %q, want %q", fp, c.prices.Fingerprint())
	}
}
