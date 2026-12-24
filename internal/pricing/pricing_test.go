package pricing

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

func TestBuiltinKnownModels(t *testing.T) {
	tab, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(tab.Entries()); n != 237 {
		t.Errorf("builtin has %d models, want 237", n)
	}
	cases := map[string]Price{
		"claude-opus-5-5":   {Input: 4, Output: 20, CacheRead: 0.2, CacheWrite5m: 5, CacheWrite1h: 8},
		"claude-opus-5-6":   {Input: 4, Output: 20, CacheRead: 0.2, CacheWrite5m: 5, CacheWrite1h: 8},
		"claude-sonnet-5-6": {Input: 2, Output: 10, CacheRead: 0.1, CacheWrite5m: 2.5, CacheWrite1h: 4},
		// No 1-hour tier: falls back to the 5-minute price.
		"gpt-6.1-sol":   {Input: 2, Output: 10, CacheRead: 0.1, CacheWrite5m: 2.5, CacheWrite1h: 2.5},
		"gpt-6.3-astra": {Input: 8, Output: 40, CacheRead: 0.4, CacheWrite5m: 10, CacheWrite1h: 10},
		// No cache-write prices at all: both tiers fall back to input.
		"chat-latest":   {Input: 5, Output: 30, CacheRead: 0.5, CacheWrite5m: 5, CacheWrite1h: 5},
		"gemini-4-neon": {Input: 3, Output: 15, CacheRead: 0.15, CacheWrite5m: 3, CacheWrite1h: 3},
		// Kimi Code's short names find the kimi- entries.
		"k3":       {Input: 3, Output: 15, CacheRead: 0.3, CacheWrite5m: 3, CacheWrite1h: 6},
		"k3.1-pro": {Input: 2, Output: 10, CacheRead: 0.2, CacheWrite5m: 2, CacheWrite1h: 4},
		// DeepSeek charges nothing for cache writes. Its off-peak price is
		// not part of the list.
		"deepseek-flash":  {Input: 0.3, Output: 1.2, CacheRead: 0.006},
		"deepseek-v4-pro": {Input: 1.32, Output: 3.96, CacheRead: 0.044},
		"deepseek-chat":   {Input: 0.28, Output: 0.42, CacheRead: 0.028, CacheWrite5m: 0.28, CacheWrite1h: 0.28},
	}
	for name, want := range cases {
		got, ok := tab.Lookup(name)
		got.offPeak = nil
		if !ok || got != want {
			t.Errorf("Lookup(%q) = %+v, %v; want %+v", name, got, ok, want)
		}
	}
}

func TestLookupFallbacks(t *testing.T) {
	tab := &Table{}
	tab.SetRefreshed(map[string]Price{
		"m":                 {Input: 1},
		"dated":             {Input: 2},
		"dated-20250101":    {Input: 3},
		"tagged-20250101":   {Input: 4},
		"Case":              {Input: 5},
		"model-1234567":     {Input: 6},
		"exact[1m]":         {Input: 7},
		"exact":             {Input: 8},
		"exact-20250101[x]": {Input: 9},
	}, time.Time{})
	cases := []struct {
		name  string
		input float64 // 0 means not found
	}{
		{"m", 1},
		{"m[1m]", 1},               // tag removed
		{"m-20251231", 1},          // date removed
		{"m-20251231[1m]", 1},      // both removed
		{"dated-20250101", 3},      // exact beats date removal
		{"dated-20250102", 2},      // date removed
		{"tagged-20250101[1m]", 4}, // tag removed, date kept
		{"exact[1m]", 7},           // exact beats tag removal
		{"exact-20250101[x]", 9},   // exact
		{"exact-20250102[x]", 8},   // both removed
		{"case", 0},                // case-sensitive
		{"m-2025010", 0},           // seven digits is not a date
		{"m-2025010a", 0},          // not all digits
		{"model-1234567-x", 0},     // no suffix to strip
		{"m[1m]-20251231", 0},      // date removal then tag removal is not tried
		{"", 0},
	}
	for _, c := range cases {
		p, ok := tab.Lookup(c.name)
		if ok != (c.input != 0) || p.Input != c.input {
			t.Errorf("Lookup(%q) = %v, %v; want input %v", c.name, p.Input, ok, c.input)
		}
	}
}

func TestLookupOverrides(t *testing.T) {
	tab := &Table{}
	tab.SetRefreshed(map[string]Price{
		"a":          {Input: 1},
		"b":          {Input: 2},
		"c-20250101": {Input: 3},
	}, time.Time{})
	tab.SetOverrides(map[string]Price{
		"a": {Input: 10},
		"c": {Input: 30},
		"d": {Input: 40},
	})
	cases := []struct {
		name  string
		input float64
	}{
		{"a", 10},          // override hides built-in
		{"a[1m]", 10},      // also after stripping
		{"b", 2},           // built-in still visible
		{"d-20250101", 40}, // override only
		// An override that only matches after stripping the date still
		// beats the exact built-in name.
		{"c-20250101", 30},
		{"c-20250102", 30},
	}
	for _, c := range cases {
		if p, ok := tab.Lookup(c.name); !ok || p.Input != c.input {
			t.Errorf("Lookup(%q) = %v, %v; want %v", c.name, p.Input, ok, c.input)
		}
	}

	// SetOverrides replaces the whole set.
	tab.SetOverrides(map[string]Price{"d": {Input: 41}})
	if p, _ := tab.Lookup("a"); p.Input != 1 {
		t.Errorf("after replacing overrides, a = %v, want built-in 1", p.Input)
	}
	// SetRefreshed replaces the whole downloaded set.
	tab.SetRefreshed(map[string]Price{"e": {Input: 5}}, time.Time{})
	if _, ok := tab.Lookup("b"); ok {
		t.Error("b still found after SetRefreshed")
	}
	if p, _ := tab.Lookup("d"); p.Input != 41 {
		t.Errorf("override d = %v after SetRefreshed, want 41", p.Input)
	}
}

func TestSetOverridesCopiesMap(t *testing.T) {
	tab := &Table{}
	o := map[string]Price{"a": {Input: 1}}
	tab.SetOverrides(o)
	o["a"] = Price{Input: 2}
	o["b"] = Price{Input: 3}
	if p, _ := tab.Lookup("a"); p.Input != 1 {
		t.Errorf("a = %v after caller mutated its map, want 1", p.Input)
	}
	if _, ok := tab.Lookup("b"); ok {
		t.Error("b visible after caller mutated its map")
	}
}

func TestCost(t *testing.T) {
	tab := &Table{}
	tab.SetRefreshed(map[string]Price{
		"opus": {Input: 4, Output: 20, CacheRead: 0.2, CacheWrite5m: 5, CacheWrite1h: 8},
	}, time.Time{})
	cases := []struct {
		name string
		r    model.Request
		want float64
	}{
		{"input only", model.Request{InputTokens: 1_000_000}, 4},
		// 1000*4 + 2000*20 + 10000*0.2 = 4000 + 40000 + 2000 = 46000 -> 0.046
		{"no cache writes", model.Request{InputTokens: 1000, OutputTokens: 2000, CacheReadTokens: 10000}, 0.046},
		// 5m part 300*5 = 1500, 1h part 200*8 = 1600 -> 3100 -> 0.0031
		{"two cache tiers", model.Request{CacheWriteTokens: 500, CacheWrite1hTokens: 200}, 0.0031},
		// All of it at the 1-hour price: 500*8 = 4000 -> 0.004
		{"1h above total", model.Request{CacheWriteTokens: 500, CacheWrite1hTokens: 900}, 0.004},
		// Reasoning is part of output and is not charged again: 2000*20 -> 0.04
		{"reasoning", model.Request{OutputTokens: 2000, ReasoningTokens: 1500}, 0.04},
		// 100*4 + 200*20 + 300*0.2 + 400*5 + 100*8 = 400+4000+60+2000+800 = 7260
		{"everything", model.Request{InputTokens: 100, OutputTokens: 200, CacheReadTokens: 300,
			CacheWriteTokens: 500, CacheWrite1hTokens: 100, ReasoningTokens: 50}, 0.00726},
		{"error row", model.Request{InputTokens: 1000, OutputTokens: 1000, ErrorType: model.ErrRateLimit}, 0},
		{"model with date and tag", model.Request{Model: "opus-20250101[1m]", InputTokens: 1_000_000}, 4},
	}
	for _, c := range cases {
		if c.r.Model == "" {
			c.r.Model = "opus"
		}
		got := tab.Cost(c.r)
		if got == nil {
			t.Errorf("%s: Cost = nil, want %v", c.name, c.want)
			continue
		}
		if math.Abs(*got-c.want) > 1e-12 {
			t.Errorf("%s: Cost = %v, want %v", c.name, *got, c.want)
		}
	}

	if got := tab.Cost(model.Request{Model: "unknown", InputTokens: 1}); got != nil {
		t.Errorf("unpriced model: Cost = %v, want nil", *got)
	}
}

func TestCostOffPeak(t *testing.T) {
	tab, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) int64 {
		tm, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return tm.UnixMilli()
	}
	// 1M uncached input, 1M output and 10M cache reads of deepseek-flash:
	// 0.3 + 1.2 + 0.06 at the standard price, half that off-peak.
	r := model.Request{Model: "deepseek-flash", InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheReadTokens: 10_000_000}
	for _, c := range []struct {
		ts   string
		want float64
	}{
		{"2026-12-01T02:30:00Z", 1.56}, // Tuesday, 01:00-04:00 UTC is busy
		{"2026-12-01T04:00:00Z", 0.78}, // Tuesday, 04:00-06:00 UTC is not
		{"2026-12-01T09:59:00Z", 1.56}, // Tuesday, 06:00-10:00 UTC is busy
		{"2026-12-01T10:00:00Z", 0.78}, // Tuesday evening
		{"2026-12-01T00:30:00Z", 0.78}, // Tuesday, before 01:00 UTC
		{"2026-12-05T03:00:00Z", 0.78}, // Saturday, all day
		{"2026-12-07T07:00:00Z", 1.56}, // Monday
	} {
		r.TS = at(c.ts)
		if got := tab.Cost(r); got == nil || math.Abs(*got-c.want) > 1e-9 {
			t.Errorf("%s: Cost = %v, want %v", c.ts, got, c.want)
		}
	}
	// Without a time, as for the unit prices of the statistics, the standard price.
	r.TS = 0
	if got := tab.Cost(r); got == nil || math.Abs(*got-1.56) > 1e-9 {
		t.Errorf("no TS: Cost = %v", got)
	}
	// A price the user sets applies at all hours.
	tab.SetOverrides(map[string]Price{"deepseek-flash": {Input: 0.3, Output: 1.2, CacheRead: 0.006}})
	r.TS = at("2026-12-05T03:00:00Z")
	if got := tab.Cost(r); got == nil || math.Abs(*got-1.56) > 1e-9 {
		t.Errorf("override: Cost = %v", got)
	}
}

func TestOffPeakWindows(t *testing.T) {
	std := Price{Input: 2, Output: 4, CacheRead: 1}
	in := 1.0
	o, err := newOffPeak(std, &in, nil, nil, []byte(`[{"hours_utc":"22:00-02:00","weekdays":[3]}]`))
	if err != nil {
		t.Fatal(err)
	}
	if o.input != 1 || o.output != 4 || o.cacheRead != 1 {
		t.Errorf("prices = %+v", o)
	}
	wed := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC) // a Wednesday
	for h, want := range map[int]bool{1: true, 2: false, 21: false, 22: true, 23: true} {
		if got := o.at(wed.Add(time.Duration(h) * time.Hour).UnixMilli()); got != want {
			t.Errorf("%02d:00: off-peak = %v, want %v", h, got, want)
		}
	}
	for _, bad := range []string{`[]`, `{}`, `[{"hours_utc":"x","weekdays":[1]}]`, `[{"hours_utc":"01:00-02:00","weekdays":[8]}]`, `[{"hours_utc":"25:00-02:00","weekdays":[1]}]`} {
		if _, err := newOffPeak(std, nil, nil, nil, []byte(bad)); err == nil {
			t.Errorf("newOffPeak(%s) succeeded", bad)
		}
	}
}

func TestCostUnknownModel(t *testing.T) {
	tab := &Table{}
	if got := tab.Cost(model.Request{Model: "unknown", InputTokens: 1}); got != nil {
		t.Errorf("unpriced model: Cost = %v, want nil", *got)
	}
	if got := tab.Cost(model.Request{Model: "unknown", ErrorType: model.ErrOther}); got != nil {
		t.Errorf("unpriced error row: Cost = %v, want nil", *got)
	}
}

func TestEntries(t *testing.T) {
	tab := &Table{}
	if e := tab.Entries(); e == nil || len(e) != 0 {
		t.Errorf("empty table Entries = %#v, want empty non-nil slice", e)
	}
	tab.SetRefreshed(map[string]Price{
		"c": {Input: 3},
		"a": {Input: 1},
		"B": {Input: 2},
	}, time.Time{})
	tab.SetOverrides(map[string]Price{
		"a":  {Input: 10},
		"aa": {Input: 11},
	})
	want := []Entry{
		{Model: "B", Price: Price{Input: 2}, Source: SourceRefreshed},
		{Model: "a", Price: Price{Input: 10}, Source: SourceUser},
		{Model: "aa", Price: Price{Input: 11}, Source: SourceUser},
		{Model: "c", Price: Price{Input: 3}, Source: SourceRefreshed},
	}
	got := tab.Entries()
	if len(got) != len(want) {
		t.Fatalf("Entries = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Entries[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

const liteLLMSample = `{
  "sample_spec": {"litellm_provider": "one of https://docs.litellm.ai/docs/providers", "mode": "one of: chat, embedding, completion", "input_cost_per_token": 0.0, "output_cost_per_token": 0.0, "nested": {"x": 1}},
  "a_string": "not an object",
  "a_number": 3,
  "full": {"litellm_provider": "anthropic", "mode": "chat",
    "input_cost_per_token": 3e-06, "output_cost_per_token": 1.5e-05,
    "cache_read_input_token_cost": 3e-07, "cache_creation_input_token_cost": 3.75e-06,
    "cache_creation_input_token_cost_above_1hr": 6e-06,
    "input_cost_per_token_batches": 1.5e-06,
    "search_context_cost_per_query": {"search_context_size_low": 0.01}},
  "no-1h": {"litellm_provider": "openai", "mode": "responses",
    "input_cost_per_token": 2e-06, "output_cost_per_token": 1e-05,
    "cache_read_input_token_cost": 2e-07, "cache_creation_input_token_cost": 2.5e-06},
  "read-only-cache": {"litellm_provider": "openai", "mode": "chat",
    "input_cost_per_token": 1.75e-06, "output_cost_per_token": 1.4e-05, "cache_read_input_token_cost": 1.75e-07},
  "no-cache": {"litellm_provider": "openai",
    "input_cost_per_token": 1.1e-06, "output_cost_per_token": 4.4e-06},
  "free": {"litellm_provider": "openai", "mode": "chat",
    "input_cost_per_token": 0, "output_cost_per_token": 0, "cache_read_input_token_cost": 0},
  "embedding": {"litellm_provider": "openai", "mode": "embedding", "input_cost_per_token": 1e-07, "output_cost_per_token": 0},
  "image": {"litellm_provider": "openai", "mode": "image_generation", "input_cost_per_token": 1e-07, "output_cost_per_token": 1e-07},
  "azure-model": {"litellm_provider": "azure", "mode": "chat", "input_cost_per_token": 1e-06, "output_cost_per_token": 1e-06},
  "no-provider": {"mode": "chat", "input_cost_per_token": 1e-06, "output_cost_per_token": 1e-06},
  "openai/gpt-x": {"litellm_provider": "openai", "mode": "chat", "input_cost_per_token": 1e-06, "output_cost_per_token": 1e-06},
  "gemini/gemini-4-neon": {"litellm_provider": "gemini", "mode": "chat",
    "input_cost_per_token": 3e-06, "output_cost_per_token": 1.5e-05, "cache_read_input_token_cost": 1.5e-07},
  "moonshot/kimi-k3": {"litellm_provider": "moonshot", "mode": "chat",
    "input_cost_per_token": 3e-06, "output_cost_per_token": 1.5e-05, "cache_read_input_token_cost": 3e-07},
  "deepseek-flash": {"litellm_provider": "deepseek", "mode": "chat",
    "input_cost_per_token": 3e-07, "output_cost_per_token": 1.2e-06, "cache_read_input_token_cost": 6e-09, "cache_creation_input_token_cost": 0.0,
    "off_peak_pricing": {"input_cost_per_token": 1.5e-07, "output_cost_per_token": 6e-07, "cache_read_input_token_cost": 3e-09,
      "windows": [{"hours_utc": ["00:00-01:00", "04:00-06:00", "10:00-00:00"], "weekdays": [1, 2, 3, 4, 5]}, {"hours_utc": "00:00-00:00", "weekdays": [6, 7]}]}},
  "deepseek/deepseek-flash": {"litellm_provider": "deepseek", "mode": "chat",
    "input_cost_per_token": 9e-07, "output_cost_per_token": 9e-06},
  "deepseek/deepseek-v3.2": {"litellm_provider": "deepseek", "mode": "chat",
    "input_cost_per_token": 2.8e-07, "output_cost_per_token": 4e-07, "cache_read_input_token_cost": 2.8e-08,
    "off_peak_pricing": {"input_cost_per_token": 1e-07, "windows": []}},
  "deepseek/search": {"litellm_provider": "deepseek", "mode": "search", "input_cost_per_query": 0.00075},
  "no-output": {"litellm_provider": "openai", "mode": "chat", "input_cost_per_token": 1e-06},
  "no-input": {"litellm_provider": "anthropic", "mode": "chat", "output_cost_per_token": 1e-06},
  "bad-type": {"litellm_provider": "openai", "mode": "chat", "input_cost_per_token": "cheap", "output_cost_per_token": 1e-06},
  "other-provider-bad-type": {"litellm_provider": ["x"], "max_tokens": "lots"}
}`

func TestParseLiteLLM(t *testing.T) {
	got, err := ParseLiteLLM(strings.NewReader(liteLLMSample))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Price{
		"full":  {Input: 3, Output: 15, CacheRead: 0.3, CacheWrite5m: 3.75, CacheWrite1h: 6},
		"no-1h": {Input: 2, Output: 10, CacheRead: 0.2, CacheWrite5m: 2.5, CacheWrite1h: 2.5},
		// Cache writes fall back to input, not to the cache-read price.
		"read-only-cache": {Input: 1.75, Output: 14, CacheRead: 0.175, CacheWrite5m: 1.75, CacheWrite1h: 1.75},
		"no-cache":        {Input: 1.1, Output: 4.4, CacheRead: 1.1, CacheWrite5m: 1.1, CacheWrite1h: 1.1},
		"gemini-4-neon":   {Input: 3, Output: 15, CacheRead: 0.15, CacheWrite5m: 3, CacheWrite1h: 3},
		"kimi-k3":         {Input: 3, Output: 15, CacheRead: 0.3, CacheWrite5m: 3, CacheWrite1h: 3},
		// The unprefixed DeepSeek entry wins; a broken off-peak price is dropped.
		"deepseek-flash": {Input: 0.3, Output: 1.2, CacheRead: 0.006},
		"deepseek-v3.2":  {Input: 0.28, Output: 0.4, CacheRead: 0.028, CacheWrite5m: 0.28, CacheWrite1h: 0.28},
		// A present zero is a price, not a missing field.
		"free": {},
	}
	if len(got) != len(want) {
		t.Errorf("got %d models %v, want %d", len(got), keys(got), len(want))
	}
	for name, w := range want {
		g, ok := got[name]
		if !ok {
			t.Errorf("%s missing", name)
			continue
		}
		// Exact comparison: the conversion must not leave float noise.
		op := g.offPeak
		g.offPeak = nil
		if g != w {
			t.Errorf("%s = %+v, want %+v", name, g, w)
		}
		if (op != nil) != (name == "deepseek-flash") {
			t.Errorf("%s: off-peak = %+v", name, op)
		}
	}
	if op := got["deepseek-flash"].offPeak; op == nil || op.input != 0.15 || op.output != 0.6 || op.cacheRead != 0.003 || len(op.windows) != 2 {
		t.Errorf("deepseek-flash off-peak = %+v", op)
	}
}

func TestParseLiteLLMErrors(t *testing.T) {
	for _, in := range []string{"", "[]", "{", `"x"`} {
		if _, err := ParseLiteLLM(strings.NewReader(in)); err == nil {
			t.Errorf("ParseLiteLLM(%q) succeeded, want error", in)
		}
	}
}

// TestParseLiteLLMUpstream checks the parser against a real copy of LiteLLM's
// price file: it must reproduce builtin.json exactly, apart from the prices
// added by hand. Set TOKENDOT_LITELLM to the path of the copy the built-in
// list was made from to run it.
func TestParseLiteLLMUpstream(t *testing.T) {
	path := os.Getenv("TOKENDOT_LITELLM")
	if path == "" {
		t.Skip("TOKENDOT_LITELLM not set")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := ParseLiteLLM(f)
	if err != nil {
		t.Fatal(err)
	}
	tab, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	byHand := handAdded(t)
	entries := tab.Entries()
	if len(got) != len(entries)-len(byHand) {
		t.Errorf("parsed %d models, builtin has %d of which %d added by hand", len(got), len(entries), len(byHand))
	}
	for _, e := range entries {
		if byHand[e.Model] {
			if _, ok := got[e.Model]; ok {
				t.Errorf("%s: added by hand but LiteLLM prices it now; drop the note", e.Model)
			}
			continue
		}
		g, ok := got[e.Model]
		if !ok {
			t.Errorf("%s: in builtin, not parsed", e.Model)
		} else if !reflect.DeepEqual(g, e.Price) {
			t.Errorf("%s: parsed %+v, builtin %+v", e.Model, g, e.Price)
		}
	}
}

// handAdded returns the built-in models whose price was added by hand, which
// carry a note in builtin.json.
func handAdded(t *testing.T) map[string]bool {
	t.Helper()
	var file struct {
		Models map[string]struct {
			Note string `json:"note"`
		} `json:"models"`
	}
	if err := json.Unmarshal(builtinJSON, &file); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for name, m := range file.Models {
		if m.Note != "" {
			out[name] = true
		}
	}
	return out
}

func TestHandAddedPricesAreDated(t *testing.T) {
	var file struct {
		Models map[string]map[string]any `json:"models"`
	}
	if err := json.Unmarshal(builtinJSON, &file); err != nil {
		t.Fatal(err)
	}
	if len(handAdded(t)) == 0 {
		t.Fatal("no price is marked as added by hand")
	}
	for name, m := range file.Models {
		_, note := m["note"]
		asOf, _ := m["as_of"].(string)
		if _, err := time.Parse(time.DateOnly, asOf); note && err != nil {
			t.Errorf("%s: added by hand without a valid as_of date: %q", name, asOf)
		}
	}
}

// twoLists returns a table with a built-in and a downloaded list.
func twoLists(builtin map[string]Price, builtinAt time.Time, refreshed map[string]Price, refreshedAt time.Time) *Table {
	tab := &Table{}
	tab.impl.builtin = layer{source: SourceBuiltin, prices: builtin, at: builtinAt}
	tab.SetRefreshed(refreshed, refreshedAt)
	return tab
}

func TestRefreshKeepsEveryBuiltinPrice(t *testing.T) {
	tab, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	before := tab.Entries()
	// A download that shares no name with the built-in list, as LiteLLM
	// shares none with the Kimi Code names added by hand.
	tab.SetRefreshed(map[string]Price{"only-upstream": {Input: 1}}, time.Now())
	for _, e := range before {
		if p, ok := tab.Lookup(e.Model); !ok || p != e.Price {
			t.Errorf("Lookup(%q) after refresh = %+v, %v; want %+v", e.Model, p, ok, e.Price)
		}
	}
	if len(tab.Entries()) != len(before)+1 {
		t.Errorf("Entries has %d models after refresh, want %d", len(tab.Entries()), len(before)+1)
	}
}

func TestRefreshedListOrder(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC) }
	builtin := map[string]Price{
		"k3-256k": {Input: 3},
		"kimi-k3": {Input: 3, Output: 15},
		"k3":      {Input: 3, Output: 15},
	}
	refreshed := map[string]Price{"kimi-k3": {Input: 4, Output: 16}}

	newer := twoLists(builtin, day(19), refreshed, day(20))
	cases := []struct {
		name  string
		input float64
	}{
		{"k3-256k", 3}, // only built-in has it
		{"kimi-k3", 4}, // the download is newer
		{"k3", 4},      // the download's kimi-k3 beats the built-in exact name
	}
	for _, c := range cases {
		if p, ok := newer.Lookup(c.name); !ok || p.Input != c.input {
			t.Errorf("newer download: Lookup(%q) = %v, %v; want %v", c.name, p.Input, ok, c.input)
		}
	}
	want := []Entry{
		{Model: "k3", Price: Price{Input: 4, Output: 16}, Source: SourceRefreshed},
		{Model: "k3-256k", Price: Price{Input: 3}, Source: SourceBuiltin},
		{Model: "kimi-k3", Price: Price{Input: 4, Output: 16}, Source: SourceRefreshed},
	}
	if got := newer.Entries(); len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("Entries = %+v, want %+v", got, want)
	}

	// A list downloaded before the built-in list was made, as after an
	// upgrade, no longer hides the built-in prices.
	older := twoLists(builtin, day(19), refreshed, day(18))
	if p, _ := older.Lookup("kimi-k3"); p.Input != 3 {
		t.Errorf("older download: kimi-k3 = %v, want built-in 3", p.Input)
	}
	// The same day counts as newer: the user refreshed after the build.
	same := twoLists(builtin, day(19), refreshed, day(19).Add(time.Hour))
	if p, _ := same.Lookup("kimi-k3"); p.Input != 4 {
		t.Errorf("same-day download: kimi-k3 = %v, want 4", p.Input)
	}
}

func TestFingerprint(t *testing.T) {
	at := time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC)
	a := twoLists(map[string]Price{"m": {Input: 1}}, at, map[string]Price{"m": {Input: 2}}, at.Add(time.Hour))
	b := twoLists(map[string]Price{"m": {Input: 1}}, at, map[string]Price{"m": {Input: 2}}, at.Add(2*time.Hour))
	if a.Fingerprint() != b.Fingerprint() {
		t.Error("equal tables have different fingerprints")
	}
	fp := a.Fingerprint()
	a.SetOverrides(map[string]Price{})
	if a.Fingerprint() != fp {
		t.Error("an empty override set changed the fingerprint")
	}
	a.SetOverrides(map[string]Price{"m": {Input: 9}})
	if a.Fingerprint() == fp {
		t.Error("an override did not change the fingerprint")
	}
	c := twoLists(map[string]Price{"m": {Input: 1}}, at, map[string]Price{"m": {Input: 3}}, at.Add(time.Hour))
	if c.Fingerprint() == fp {
		t.Error("a different download did not change the fingerprint")
	}
	// Same lists in the other order price differently.
	d := twoLists(map[string]Price{"m": {Input: 1}}, at, map[string]Price{"m": {Input: 2}}, at.Add(-time.Hour))
	if d.Fingerprint() == fp {
		t.Error("swapping which list is newer did not change the fingerprint")
	}
	// An off-peak price is not in a Price's JSON, but changing it reprices.
	std := Price{Input: 1, Output: 2}
	half := func(in float64) Price {
		v := in
		op, err := newOffPeak(std, &v, nil, nil, []byte(`[{"hours_utc":"10:00-01:00","weekdays":[1,2,3,4,5,6,7]}]`))
		if err != nil {
			t.Fatal(err)
		}
		p := std
		p.offPeak = op
		return p
	}
	e := twoLists(map[string]Price{"m": half(0.5)}, at, nil, time.Time{})
	f := twoLists(map[string]Price{"m": half(0.4)}, at, nil, time.Time{})
	g := twoLists(map[string]Price{"m": std}, at, nil, time.Time{})
	if e.Fingerprint() == f.Fingerprint() || e.Fingerprint() == g.Fingerprint() {
		t.Error("a different off-peak price did not change the fingerprint")
	}
}

func TestConcurrentUse(t *testing.T) {
	tab, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	builtin := map[string]Price{"claude-opus-5-5": {Input: 4, Output: 20}}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 200 {
				switch (i + j) % 5 {
				case 0:
					tab.SetOverrides(map[string]Price{"x": {Input: float64(j)}})
				case 1:
					tab.SetRefreshed(builtin, time.Now())
				case 2:
					tab.Entries()
				case 3:
					tab.Cost(model.Request{Model: "claude-opus-5-5[1m]", InputTokens: 10})
				default:
					tab.Lookup("x-20250101")
				}
			}
		}()
	}
	wg.Wait()
}

func keys(m map[string]Price) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
