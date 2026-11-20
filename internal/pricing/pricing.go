// Package pricing estimates request costs from a table of model prices.
//
// The exported API in this file is a contract used by ingest and the HTTP
// layer. The bodies are implemented in this package; the signatures must not
// change without updating docs/implementation-plan.md §6.
package pricing

import (
	"io"

	"github.com/710leo/tokendot/internal/model"
)

// Price is what one model costs, in US dollars per million tokens.
type Price struct {
	Input        float64 `json:"input"`
	Output       float64 `json:"output"`
	CacheRead    float64 `json:"cache_read"`
	CacheWrite5m float64 `json:"cache_write_5m"`
	CacheWrite1h float64 `json:"cache_write_1h"`
}

// Entry is one row of the merged price list.
type Entry struct {
	Model string `json:"model"`
	Price
	Source string `json:"source"` // "builtin" or "user"
}

// Table is a price list: built-in prices plus user overrides. It is safe for
// concurrent use.
type Table struct {
	impl tableImpl
}

// Builtin returns a table loaded from the embedded builtin.json.
func Builtin() (*Table, error) { return newBuiltin() }

// Lookup finds the price of a model: a user override first, then the built-in
// list. It tries the exact name, then the name without a trailing "[...]"
// suffix, then without a trailing "-YYYYMMDD" date.
func (t *Table) Lookup(modelName string) (Price, bool) { return t.lookup(modelName) }

// Cost estimates the cost of a request in US dollars, or nil when the model
// has no price. Error rows (ErrorType set) cost zero.
func (t *Table) Cost(r model.Request) *float64 { return t.cost(r) }

// SetOverrides replaces all user overrides.
func (t *Table) SetOverrides(o map[string]Price) { t.setOverrides(o) }

// ReplaceBuiltin swaps the built-in list, e.g. after a refresh.
func (t *Table) ReplaceBuiltin(b map[string]Price) { t.replaceBuiltin(b) }

// Entries returns the merged list sorted by model name. An override hides the
// built-in entry of the same model.
func (t *Table) Entries() []Entry { return t.entries() }

// ParseLiteLLM reads LiteLLM's model_prices_and_context_window.json and keeps
// the Anthropic and OpenAI chat models, converted to dollars per million tokens.
func ParseLiteLLM(r io.Reader) (map[string]Price, error) { return parseLiteLLM(r) }
