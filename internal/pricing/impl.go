package pricing

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

//go:embed builtin.json
var builtinJSON []byte

// Sources of a price, as Entry.Source reports them.
const (
	SourceBuiltin   = "builtin"
	SourceRefreshed = "refreshed"
	SourceUser      = "user"
)

// layer is one list of prices and when it was fetched from upstream.
type layer struct {
	source string
	prices map[string]Price
	at     time.Time
}

type tableImpl struct {
	mu        sync.RWMutex
	builtin   layer
	refreshed layer
	overrides map[string]Price
}

// rawPrice is a price as stored in builtin.json. The optional fields are
// pointers so that an absent field, which falls back to another price, can be
// told apart from a price that is really zero. Other keys, such as the note
// on a price added by hand, are ignored.
type rawPrice struct {
	Input        *float64    `json:"input"`
	Output       *float64    `json:"output"`
	CacheRead    *float64    `json:"cache_read"`
	CacheWrite5m *float64    `json:"cache_write_5m"`
	CacheWrite1h *float64    `json:"cache_write_1h"`
	OffPeak      *rawOffPeak `json:"off_peak"`
}

// rawOffPeak is an off-peak price as builtin.json stores it: the prices
// that change and the hours they apply, in LiteLLM's form.
type rawOffPeak struct {
	Input     *float64        `json:"input"`
	Output    *float64        `json:"output"`
	CacheRead *float64        `json:"cache_read"`
	Windows   json.RawMessage `json:"windows"`
}

func newBuiltin() (*Table, error) {
	var file struct {
		Fetched string              `json:"fetched"`
		Models  map[string]rawPrice `json:"models"`
	}
	if err := json.Unmarshal(builtinJSON, &file); err != nil {
		return nil, fmt.Errorf("pricing: parse builtin.json: %w", err)
	}
	fetched, err := time.Parse(time.DateOnly, file.Fetched)
	if err != nil {
		return nil, fmt.Errorf("pricing: builtin.json: fetched: %w", err)
	}
	prices := make(map[string]Price, len(file.Models))
	for name, r := range file.Models {
		if r.Input == nil || r.Output == nil {
			return nil, fmt.Errorf("pricing: builtin.json: model %q has no input or output price", name)
		}
		p := withFallbacks(*r.Input, *r.Output, r.CacheRead, r.CacheWrite5m, r.CacheWrite1h)
		if o := r.OffPeak; o != nil {
			op, err := newOffPeak(p, o.Input, o.Output, o.CacheRead, o.Windows)
			if err != nil {
				return nil, fmt.Errorf("pricing: builtin.json: model %q: %w", name, err)
			}
			p.offPeak = op
		}
		prices[name] = p
	}
	t := &Table{}
	t.impl.builtin = layer{source: SourceBuiltin, prices: prices, at: fetched}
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
	// Overrides are searched with every name fallback before the lists. The
	// built-in list has both "claude-opus-4-5" and its dated id, and agents
	// record the dated one; a user who overrides the short name expects that
	// to apply to the dated requests too.
	names := candidates(name)
	for _, n := range names {
		if p, ok := t.impl.overrides[n]; ok {
			return p, true
		}
	}
	p, _, ok := t.impl.fromLists(names)
	return p, ok
}

// lists returns the price lists to search, the most recently fetched first.
// A downloaded list therefore wins over the built-in one it was meant to
// update, but not over a newer built-in list that came with an upgrade. A
// model missing from the first list is still priced by the other, so a
// download that lacks a name the built-in list carries cannot unprice it.
// The caller holds mu.
func (ti *tableImpl) lists() [2]*layer {
	if ti.refreshed.at.Before(ti.builtin.at) {
		return [2]*layer{&ti.builtin, &ti.refreshed}
	}
	return [2]*layer{&ti.refreshed, &ti.builtin}
}

// fromLists searches the lists in order, each with every candidate name, and
// reports which list the price came from. The caller holds mu.
func (ti *tableImpl) fromLists(names []string) (Price, string, bool) {
	for _, l := range ti.lists() {
		for _, n := range names {
			if p, ok := l.prices[n]; ok {
				return p, l.source, true
			}
		}
	}
	return Price{}, "", false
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
		if p.offPeak != nil && r.TS > 0 && p.offPeak.at(r.TS) {
			p.Input, p.Output, p.CacheRead = p.offPeak.input, p.offPeak.output, p.offPeak.cacheRead
		}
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

func (t *Table) setRefreshed(b map[string]Price, at time.Time) {
	m := copyPrices(b)
	t.impl.mu.Lock()
	t.impl.refreshed = layer{source: SourceRefreshed, prices: m, at: at}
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
	ti := &t.impl
	out := make([]Entry, 0, len(ti.builtin.prices)+len(ti.refreshed.prices)+len(ti.overrides))
	for name, p := range ti.overrides {
		out = append(out, Entry{Model: name, Price: p, Source: SourceUser})
	}
	seen := make(map[string]bool, len(ti.builtin.prices)+len(ti.refreshed.prices))
	for _, l := range ti.lists() {
		for name := range l.prices {
			if _, hidden := ti.overrides[name]; hidden || seen[name] {
				continue
			}
			seen[name] = true
			// The price a request of this name gets: a built-in name such as
			// "k3" may be priced by the downloaded "kimi-k3".
			p, src, _ := ti.fromLists(candidates(name))
			out = append(out, Entry{Model: name, Price: p, Source: src})
		}
	}
	t.impl.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	return out
}

func (t *Table) fingerprint() string {
	t.impl.mu.RLock()
	lists := t.impl.lists()
	// json.Marshal sorts map keys, so equal tables encode equally.
	enc := func(m map[string]Price) map[string]Price {
		if m == nil {
			return map[string]Price{}
		}
		return m
	}
	// Off-peak prices are not in a Price's JSON. They are added apart, so a
	// change to them alone reprices too.
	offPeaks := func(m map[string]Price) map[string]string {
		out := map[string]string{}
		for name, p := range m {
			if p.offPeak != nil {
				out[name] = p.offPeak.String()
			}
		}
		return out
	}
	b, err := json.Marshal([]any{enc(t.impl.overrides), enc(lists[0].prices), enc(lists[1].prices), offPeaks(lists[0].prices), offPeaks(lists[1].prices)})
	t.impl.mu.RUnlock()
	if err != nil {
		// Prices are plain numbers; only NaN or Inf could fail, and an
		// override cannot be either. A fresh value makes the caller reprice.
		return "unencodable-" + err.Error()
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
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
	// OffPeak is DeepSeek's: lower prices outside its busy hours.
	OffPeak *struct {
		Input     *json.Number    `json:"input_cost_per_token"`
		Output    *json.Number    `json:"output_cost_per_token"`
		CacheRead *json.Number    `json:"cache_read_input_token_cost"`
		Windows   json.RawMessage `json:"windows"`
	} `json:"off_peak_pricing"`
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
		} else if e.Provider == "deepseek" {
			// LiteLLM lists most DeepSeek prices twice, with and without a
			// deepseek/ prefix.
			name = strings.TrimPrefix(name, "deepseek/")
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
		p := withFallbacks(*vals[0], *vals[1], vals[2], vals[3], vals[4])
		if o := e.OffPeak; o != nil {
			// An off-peak price that cannot be read leaves the standard
			// price at all hours.
			in, err1 := optPerMillion(o.Input)
			outp, err2 := optPerMillion(o.Output)
			read, err3 := optPerMillion(o.CacheRead)
			if err1 == nil && err2 == nil && err3 == nil {
				p.offPeak, _ = newOffPeak(p, in, outp, read, o.Windows)
			}
		}
		if _, exists := out[name]; !exists || name == rawName {
			out[name] = p
		}
	}
	return out, nil
}

// optPerMillion is perMillion for an optional field.
func optPerMillion(n *json.Number) (*float64, error) {
	if n == nil {
		return nil, nil
	}
	v, err := perMillion(*n)
	if err != nil {
		return nil, err
	}
	return &v, nil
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
