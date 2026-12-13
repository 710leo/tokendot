// Package pricing estimates request costs from a table of model prices.
//
// The exported API in this file is a contract used by ingest and the HTTP
// layer. The bodies are implemented in this package.
package pricing

import (
	"io"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// Price is what one model costs, in US dollars per million tokens.
type Price struct {
	Input        float64 `json:"input"`
	Output       float64 `json:"output"`
	CacheRead    float64 `json:"cache_read"`
	CacheWrite5m float64 `json:"cache_write_5m"`
	CacheWrite1h float64 `json:"cache_write_1h"`

	// offPeak is a lower price that applies at set hours, as DeepSeek's
	// does. Only the built-in and downloaded lists carry one, and it is not
	// part of the price list's JSON: a price the user sets applies at all
	// hours.
	offPeak *offPeak
}

// Entry is one row of the merged price list.
type Entry struct {
	Model string `json:"model"`
	Price
	Source string `json:"source"` // SourceBuiltin, SourceRefreshed or SourceUser
}

// Table is a price list: the built-in prices, a downloaded list if the user
// refreshed it, and user overrides. It is safe for concurrent use.
type Table struct {
	impl tableImpl
}

// Builtin returns a table loaded from the embedded builtin.json.
func Builtin() (*Table, error) { return newBuiltin() }

// Lookup finds the price of a model: a user override first, then the more
// recently fetched of the downloaded and built-in lists, then the other one.
// In each it tries the exact name, then the name without a trailing "[...]"
// suffix, then without a trailing "-YYYYMMDD" date.
func (t *Table) Lookup(modelName string) (Price, bool) { return t.lookup(modelName) }

// Cost estimates the cost of a request in US dollars, or nil when the model
// has no price. Error rows (ErrorType set) cost zero. A built-in price with
// off-peak hours charges a request by the hour of its TS; a request without
// a TS pays the standard price.
func (t *Table) Cost(r model.Request) *float64 { return t.cost(r) }

// SetOverrides replaces all user overrides.
func (t *Table) SetOverrides(o map[string]Price) { t.setOverrides(o) }

// SetRefreshed installs a downloaded price list fetched at the given time.
// It is laid over the built-in list rather than replacing it: models the
// download lacks keep their built-in price.
func (t *Table) SetRefreshed(b map[string]Price, fetchedAt time.Time) { t.setRefreshed(b, fetchedAt) }

// Entries returns the merged list sorted by model name, each name with the
// price a request of that name gets and where it comes from. An override
// hides the list entry of the same model.
func (t *Table) Entries() []Entry { return t.entries() }

// Fingerprint identifies the prices in the table, overrides included. Costs
// computed with a table of the same fingerprint need no repricing.
func (t *Table) Fingerprint() string { return t.fingerprint() }

// ParseLiteLLM reads LiteLLM's model_prices_and_context_window.json and keeps
// the Anthropic, OpenAI, Google Gemini, Moonshot and DeepSeek chat models,
// converted to dollars per million tokens, with their off-peak prices.
func ParseLiteLLM(r io.Reader) (map[string]Price, error) { return parseLiteLLM(r) }
