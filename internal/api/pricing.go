package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/710leo/tokendot/internal/pricing"
	"github.com/710leo/tokendot/internal/store"
)

// PriceFingerprintSetting holds pricing.Table.Fingerprint of the table the
// stored costs were last computed with, so a start can tell whether to
// reprice.
const PriceFingerprintSetting = "price_fingerprint"

// reprice recomputes every stored cost and records the table it used. The
// caller holds priceMu.
func (s *server) reprice(ctx context.Context) error {
	if err := s.Store.Reprice(ctx); err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, PriceFingerprintSetting, s.Prices.Fingerprint())
}

func (s *server) listPrices(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.priceEntries())
}

func (s *server) priceEntries() []pricing.Entry {
	if s.Prices == nil {
		return []pricing.Entry{}
	}
	return nonNil(s.Prices.Entries())
}

// priceBody is the body of PUT /pricing/{model}. The fields are pointers so a
// missing field is an error rather than a silent zero price. Other fields,
// such as model and source when the client sends a whole list entry back,
// are ignored.
type priceBody struct {
	Input        *float64 `json:"input"`
	Output       *float64 `json:"output"`
	CacheRead    *float64 `json:"cache_read"`
	CacheWrite5m *float64 `json:"cache_write_5m"`
	CacheWrite1h *float64 `json:"cache_write_1h"`
}

func (b priceBody) price() (pricing.Price, error) {
	fields := []struct {
		name string
		v    *float64
	}{
		{"input", b.Input}, {"output", b.Output}, {"cache_read", b.CacheRead},
		{"cache_write_5m", b.CacheWrite5m}, {"cache_write_1h", b.CacheWrite1h},
	}
	for _, f := range fields {
		if f.v == nil {
			return pricing.Price{}, badRequest("%s is required", f.name)
		}
		if *f.v < 0 {
			return pricing.Price{}, badRequest("%s must not be negative", f.name)
		}
	}
	return pricing.Price{
		Input: *b.Input, Output: *b.Output, CacheRead: *b.CacheRead,
		CacheWrite5m: *b.CacheWrite5m, CacheWrite1h: *b.CacheWrite1h,
	}, nil
}

func (s *server) putPrice(w http.ResponseWriter, r *http.Request) {
	if s.Prices == nil {
		writeError(w, http.StatusServiceUnavailable, codeUnavailable, "the price table is not loaded")
		return
	}
	name := r.PathValue("model")
	if strings.TrimSpace(name) == "" {
		s.fail(w, r, badRequest("model is required"))
		return
	}
	var b priceBody
	if err := decodeBody(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := b.price()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	err = s.changeOverrides(r.Context(), func(ctx context.Context) error {
		return s.Store.SetPriceOverride(ctx, store.PriceOverride{
			Model:        name,
			Input:        p.Input,
			Output:       p.Output,
			CacheRead:    p.CacheRead,
			CacheWrite5m: p.CacheWrite5m,
			CacheWrite1h: p.CacheWrite1h,
			UpdatedAt:    s.Now().UnixMilli(),
		})
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.priceEntries())
}

func (s *server) deletePrice(w http.ResponseWriter, r *http.Request) {
	if s.Prices == nil {
		writeError(w, http.StatusServiceUnavailable, codeUnavailable, "the price table is not loaded")
		return
	}
	name := r.PathValue("model")
	if strings.TrimSpace(name) == "" {
		s.fail(w, r, badRequest("model is required"))
		return
	}
	err := s.changeOverrides(r.Context(), func(ctx context.Context) error {
		return s.Store.DeletePriceOverride(ctx, name)
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.priceEntries())
}

// changeOverrides applies change to the stored overrides, installs the stored
// set in the price table and reprices everything, all under priceMu. The
// whole sequence runs detached from the request's cancellation: a client that
// leaves halfway must not leave the table and the stored costs disagreeing.
func (s *server) changeOverrides(ctx context.Context, change func(context.Context) error) error {
	s.priceMu.Lock()
	defer s.priceMu.Unlock()
	ctx = context.WithoutCancel(ctx)
	if err := change(ctx); err != nil {
		return err
	}
	list, err := s.Store.PriceOverrides(ctx)
	if err != nil {
		return err
	}
	m := make(map[string]pricing.Price, len(list))
	for _, o := range list {
		m[o.Model] = pricing.Price{
			Input:        o.Input,
			Output:       o.Output,
			CacheRead:    o.CacheRead,
			CacheWrite5m: o.CacheWrite5m,
			CacheWrite1h: o.CacheWrite1h,
		}
	}
	s.Prices.SetOverrides(m)
	return s.reprice(ctx)
}

func (s *server) refreshPricing(w http.ResponseWriter, r *http.Request) {
	if s.RefreshPrices == nil {
		writeError(w, http.StatusNotImplemented, codeNotImplemented, "refreshing prices is not available")
		return
	}
	s.priceMu.Lock()
	defer s.priceMu.Unlock()
	// The download may be canceled with the request: nothing has changed yet.
	if err := s.RefreshPrices(r.Context()); err != nil {
		s.Logger.Error("refreshing prices failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, codeUnavailable, "downloading the price list failed")
		return
	}
	// Once the new list is installed, the costs must follow it.
	if err := s.reprice(context.WithoutCancel(r.Context())); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.priceEntries())
}
