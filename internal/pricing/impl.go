package pricing

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"sort"
	"strings"
	"sync"

	"github.com/710leo/tokendot/internal/model"
)

//go:embed builtin.json
var builtinJSON []byte

type tableImpl struct {
	mu        sync.RWMutex
	builtin   map[string]Price
	overrides map[string]Price
}

// rawPrice is a price as stored in builtin.json. The optional fields are
// pointers so that an absent field, which falls back to another price, can be
// told apart from a price that is really zero.
type rawPrice struct {
	Input        *float64 `json:"input"`
	Output       *float64 `json:"output"`
	CacheRead    *float64 `json:"cache_read"`
	CacheWrite5m *float64 `json:"cache_write_5m"`
	CacheWrite1h *float64 `json:"cache_write_1h"`
}

func newBuiltin() (*Table, error) {
	var file struct {
		Models map[string]rawPrice `json:"models"`
	}
	if err := json.Unmarshal(builtinJSON, &file); err != nil {
		return nil, fmt.Errorf("pricing: parse builtin.json: %w", err)
	}
	prices := make(map[string]Price, len(file.Models))
	for name, r := range file.Models {
		if r.Input == nil || r.Output == nil {
			return nil, fmt.Errorf("pricing: builtin.json: model %q has no input or output price", name)
		}
		prices[name] = withFallbacks(*r.Input, *r.Output, r.CacheRead, r.CacheWrite5m, r.CacheWrite1h)
	}
	t := &Table{}
	t.impl.builtin = prices
	return t, nil
}

// withFallbacks fills in missing cache prices. The 1-hour tier falls back to
// the already resolved 5-minute tier, so a model without any cache-write price
// is charged the input price for both tiers.
func withFallbacks(input, output float64, cacheRead, write5m, write1h *float64) Price {
	p := Price{Input: input, Output: output, CacheRead: input, CacheWrite5m: input}
	if cacheRead != nil {
		p.CacheRead = *cacheRead
	}
	if write5m != nil {
		p.CacheWrite5m = *write5m
	}
	p.CacheWrite1h = p.CacheWrite5m
	if write1h != nil {
		p.CacheWrite1h = *write1h
	}
	return p
}

func (t *Table) lookup(name string) (Price, bool) {
	t.impl.mu.RLock()
	defer t.impl.mu.RUnlock()
	// Overrides are searched with every name fallback before the built-in
	// list. The built-in list has both "claude-opus-4-5" and its dated id, and
	// agents record the dated one; a user who overrides the short name expects
	// that to apply to the dated requests too.
	names := candidates(name)
	for _, src := range []map[string]Price{t.impl.overrides, t.impl.builtin} {
		for _, n := range names {
			if p, ok := src[n]; ok {
				return p, true
			}
		}
	}
	return Price{}, false
}

// candidates lists the names to try for a model, most specific first: the
// name itself, without a trailing "[...]" variant tag (e.g. "[1m]"), without a
// trailing "-YYYYMMDD" date, and without both.
func candidates(name string) []string {
	out := []string{name}
	add := func(n string) {
		for _, c := range out {
			if c == n {
				return
			}
		}
		out = append(out, n)
	}
	noTag := stripTag(name)
	add(noTag)
	add(stripDate(name))
	add(stripDate(noTag))
	// Kimi Code records short names such as "k3" and "k3.1-pro", while
	// LiteLLM indexes Moonshot models under "kimi-k3" / "kimi-k3.1-pro".
	if len(name) >= 2 && name[0] == 'k' && name[1] >= '0' && name[1] <= '9' {
		add("kimi-" + name)
		add("kimi-" + noTag)
	}
	return out
}

func stripTag(name string) string {
	if !strings.HasSuffix(name, "]") {
		return name
	}
	if i := strings.LastIndexByte(name, '['); i > 0 {
		return name[:i]
	}
	return name
}

func stripDate(name string) string {
	const n = len("-YYYYMMDD")
	if len(name) <= n || name[len(name)-n] != '-' {
		return name
	}
	for _, c := range name[len(name)-n+1:] {
		if c < '0' || c > '9' {
			return name
		}
	}
	return name[:len(name)-n]
}

func (t *Table) cost(r model.Request) *float64 {
	p, ok := t.lookup(r.Model)
	if !ok {
		return nil
	}
	var c float64
	if r.ErrorType == "" {
		// A 1-hour count above the total is inconsistent input; charging all
		// cache writes at the 1-hour price avoids a negative 5-minute part.
		write1h := min(r.CacheWrite1hTokens, r.CacheWriteTokens)
		write5m := r.CacheWriteTokens - write1h
		// ReasoningTokens are already inside OutputTokens.
		c = (float64(r.InputTokens)*p.Input +
			float64(r.OutputTokens)*p.Output +
			float64(r.CacheReadTokens)*p.CacheRead +
			float64(write5m)*p.CacheWrite5m +
			float64(write1h)*p.CacheWrite1h) / 1e6
	}
	return &c
}

func (t *Table) setOverrides(o map[string]Price) {
	m := copyPrices(o)
	t.impl.mu.Lock()
	t.impl.overrides = m
	t.impl.mu.Unlock()
}

func (t *Table) replaceBuiltin(b map[string]Price) {
	m := copyPrices(b)
	t.impl.mu.Lock()
	t.impl.builtin = m
	t.impl.mu.Unlock()
}

// copyPrices detaches the table from the caller's map, which the caller may
// keep mutating while other goroutines read the table.
func copyPrices(src map[string]Price) map[string]Price {
	dst := make(map[string]Price, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func (t *Table) entries() []Entry {
	t.impl.mu.RLock()
	out := make([]Entry, 0, len(t.impl.builtin)+len(t.impl.overrides))
	for name, p := range t.impl.overrides {
		out = append(out, Entry{Model: name, Price: p, Source: "user"})
	}
	for name, p := range t.impl.builtin {
		if _, hidden := t.impl.overrides[name]; !hidden {
			out = append(out, Entry{Model: name, Price: p, Source: "builtin"})
		}
	}
	t.impl.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	return out
}

// liteLLMEntry is one model in LiteLLM's price file. Costs are kept as
// json.Number so the per-token decimal can be scaled exactly.
type liteLLMEntry struct {
	Provider     string       `json:"litellm_provider"`
	Mode         string       `json:"mode"`
	Input        *json.Number `json:"input_cost_per_token"`
	Output       *json.Number `json:"output_cost_per_token"`
	CacheRead    *json.Number `json:"cache_read_input_token_cost"`
	CacheWrite5m *json.Number `json:"cache_creation_input_token_cost"`
	CacheWrite1h *json.Number `json:"cache_creation_input_token_cost_above_1hr"`
}

func parseLiteLLM(r io.Reader) (map[string]Price, error) {
	var all map[string]json.RawMessage
	if err := json.NewDecoder(r).Decode(&all); err != nil {
		return nil, fmt.Errorf("pricing: parse LiteLLM prices: %w", err)
	}
	out := make(map[string]Price)
	for name, raw := range all {
		if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
			continue
		}
		var e liteLLMEntry
		// The upstream file covers hundreds of providers with loosely typed
		// fields; an entry we cannot decode is one we would not keep anyway,
		// so it must not fail the whole file.
		if err := json.Unmarshal(raw, &e); err != nil {
			continue
		}
		rawName := name
		if e.Provider == "gemini" {
			// LiteLLM gives the Google AI Studio prices a gemini/ prefix.
			name = strings.TrimPrefix(name, "gemini/")
		} else if e.Provider == "moonshot" {
			// LiteLLM gives Moonshot AI prices a moonshot/ prefix.
			name = strings.TrimPrefix(name, "moonshot/")
		} else if e.Provider != "anthropic" && e.Provider != "openai" {
			continue
		}
		if strings.Contains(name, "/") {
			continue
		}
		if e.Mode != "" && e.Mode != "chat" && e.Mode != "responses" {
			continue
		}
		if e.Input == nil || e.Output == nil {
			continue
		}
		vals := make([]*float64, 5)
		ok := true
		for i, n := range []*json.Number{e.Input, e.Output, e.CacheRead, e.CacheWrite5m, e.CacheWrite1h} {
			if n == nil {
				continue
			}
			v, err := perMillion(*n)
			if err != nil {
				ok = false
				break
			}
			vals[i] = &v
		}
		if !ok {
			continue
		}
		if _, exists := out[name]; !exists || name == rawName {
			out[name] = withFallbacks(*vals[0], *vals[1], vals[2], vals[3], vals[4])
		}
	}
	return out, nil
}

// perMillion converts a per-token price to a per-million-token price. Doing
// it in exact decimal arithmetic avoids results such as 0.19999999999999998
// that a float64 multiplication of 2e-07 by 1e6 would give.
func perMillion(n json.Number) (float64, error) {
	r, ok := new(big.Rat).SetString(n.String())
	if !ok {
		return 0, fmt.Errorf("pricing: bad number %q", n)
	}
	f, _ := r.Mul(r, big.NewRat(1_000_000, 1)).Float64()
	return f, nil
}
