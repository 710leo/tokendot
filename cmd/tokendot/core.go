package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	// Windows ships no time zone database; day buckets need one.
	_ "time/tzdata"

	"github.com/710leo/tokendot/internal/adapter/agy"
	"github.com/710leo/tokendot/internal/adapter/claudecode"
	"github.com/710leo/tokendot/internal/adapter/codex"
	"github.com/710leo/tokendot/internal/adapter/dsh"
	"github.com/710leo/tokendot/internal/adapter/kimicode"
	"github.com/710leo/tokendot/internal/adapter/opencode"
	"github.com/710leo/tokendot/internal/api"
	"github.com/710leo/tokendot/internal/changes"
	"github.com/710leo/tokendot/internal/codexreset"
	"github.com/710leo/tokendot/internal/detect"
	"github.com/710leo/tokendot/internal/geminireset"
	"github.com/710leo/tokendot/internal/ingest"
	"github.com/710leo/tokendot/internal/insight"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/pricing"
	"github.com/710leo/tokendot/internal/project"
	"github.com/710leo/tokendot/internal/resetfeed"
	"github.com/710leo/tokendot/internal/store"
	"github.com/710leo/tokendot/internal/update"
)

const (
	priceListURL           = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"
	defaultRetentionMonths = 13
	// reviewRetention is how long a model reading of a session is kept. The
	// analysis reads the last 7 days; twice that leaves a week of margin.
	reviewRetention = 14 * 24 * time.Hour
)

// core is everything both `serve` and `doctor` need: the database, the price
// table and the ingest service.
type core struct {
	dataDir     string
	dbPath      string
	store       *store.Store
	prices      *pricing.Table
	ingest      *ingest.Service
	detect      *detect.Engine
	changes     *changes.Engine
	runner      *insight.CLIRunner
	insight     *insight.Engine
	codexReset  *codexreset.Client
	geminiReset *geminireset.Client
	update      *update.Client
	log         *slog.Logger
}

func (c *core) refreshAgyLimits(ctx context.Context) error {
	limits, err := agy.ReadLimits(ctx, c.dataDir)
	if err != nil {
		return err
	}
	return c.ingest.RecordLimits(ctx, limits)
}

func (c *core) refreshKimiLimits(ctx context.Context, url string) error {
	limits, err := kimicode.ReadLimits(ctx, url)
	if err != nil {
		return err
	}
	return c.ingest.RecordLimits(ctx, limits)
}

// defaultDataDir is where the database lives when --data-dir is not given.
func defaultDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "TokenDot"), nil
	case "windows":
		// Local, not Roaming: a usage database should not follow the user between machines.
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "TokenDot"), nil
		}
		return filepath.Join(home, "AppData", "Local", "TokenDot"), nil
	default:
		if d := os.Getenv("XDG_DATA_HOME"); d != "" {
			return filepath.Join(d, "tokendot"), nil
		}
		return filepath.Join(home, ".local", "share", "tokendot"), nil
	}
}

func openCore(ctx context.Context, dataDir string, log *slog.Logger) (*core, error) {
	if dataDir == "" {
		d, err := defaultDataDir()
		if err != nil {
			return nil, err
		}
		dataDir = d
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	c := &core{dataDir: dataDir, dbPath: filepath.Join(dataDir, "tokendot.db"), log: log}

	prices, err := pricing.Builtin()
	if err != nil {
		return nil, fmt.Errorf("built-in prices: %w", err)
	}
	c.prices = prices
	// A price list the user downloaded is laid over the built-in one. The
	// file's modification time is when it was downloaded.
	if f, err := os.Open(c.refreshedPricesPath()); err == nil {
		if list, err := pricing.ParseLiteLLM(f); err == nil && len(list) > 0 {
			var at time.Time
			if info, err := f.Stat(); err == nil {
				at = info.ModTime()
			}
			prices.SetRefreshed(list, at)
		} else if err != nil {
			log.Warn("ignoring the saved price list", "err", err)
		}
		f.Close()
	}

	st, err := store.Open(ctx, c.dbPath)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	c.store = st
	st.SetPricer(prices.Cost)
	if err := c.loadOverrides(ctx); err != nil {
		st.Close()
		return nil, err
	}
	// Unrecorded rows stored under older reconciliation rules are re-derived
	// once; on failure they stay as they were and the next start tries again.
	if err := st.Rederive(ctx); err != nil {
		log.Warn("re-derive unrecorded usage", "err", err)
	}
	// Stored costs follow the prices: an upgrade with a new built-in list
	// reprices once. On failure the next start tries again.
	if err := c.repriceIfChanged(ctx); err != nil {
		log.Warn("reprice after a price list change", "err", err)
	}

	c.ingest = ingest.New(ingest.Options{
		Adapters:  []model.Adapter{claudecode.New(), codex.New(), agy.New(), kimicode.New(), opencode.New(), dsh.New()},
		Store:     st,
		Prices:    prices,
		Resolve:   project.Resolve,
		LimitFile: &ingest.LimitFile{Path: c.statuslinePath, Read: claudecode.ReadStatusline},
		ExtraLimitFiles: []*ingest.LimitFile{
			{
				Path: func(context.Context) string { return kimicode.StatuslineQuotaPath() },
				Read: kimicode.ReadStatuslineQuota,
			},
		},
		Logger: log,
	})
	c.detect = detect.New(st.Reader(), findingStates{st}, prices)
	home, err := os.UserHomeDir()
	if err != nil {
		st.Close()
		return nil, err
	}
	c.changes = changes.New(changes.Options{Store: st, Home: home, Logger: log})
	// The model analysis stays idle unless the user switched it on in settings.
	c.runner = insight.NewCLIRunner(log)
	c.insight = insight.New(insight.Options{Store: insightStore{st}, Findings: c.detect, Runner: c.runner, Prices: prices, Logger: log})
	userAgent := fmt.Sprintf("TokenDot/%s (+https://github.com/710leo/tokendot)", version)
	c.codexReset = codexreset.New(codexreset.Options{
		CachePath: filepath.Join(c.dataDir, codexreset.CacheFilename),
		UserAgent: userAgent,
		Logger:    log,
	})
	c.geminiReset = geminireset.New(resetfeed.Options{
		CachePath: filepath.Join(c.dataDir, geminireset.CacheFilename),
		UserAgent: userAgent,
		Logger:    log,
	})
	// Only reads the saved answer: the feed or GitHub is asked when the interface asks.
	c.update = update.New(update.Options{
		Current: version,
		// TOKENDOT_UPDATE_FEED points the check at a local feed, for testing.
		Feed:      os.Getenv("TOKENDOT_UPDATE_FEED"),
		Manifest:  os.Getenv("TOKENDOT_UPDATER_ENDPOINT"),
		NoFeed:    update.DoNotTrack(os.Getenv("DO_NOT_TRACK")),
		CachePath: filepath.Join(c.dataDir, update.CacheFilename),
		UserAgent: userAgent,
		Logger:    log,
	})
	return c, nil
}

func (c *core) close() { c.store.Close() }

// statuslinePath is the Claude Code status line snapshot the settings point at.
func (c *core) statuslinePath(ctx context.Context) string {
	v, _, err := c.store.Setting(ctx, claudecode.StatuslineSetting)
	if err != nil {
		c.log.Warn("read the status line setting", "err", err)
	}
	return claudecode.StatuslinePath(v)
}

// statusline reports on that snapshot for GET /status and doctor.
func (c *core) statusline(ctx context.Context) claudecode.StatuslineState {
	return claudecode.ProbeStatusline(c.statuslinePath(ctx))
}

// findingStates lets the detectors keep the user's decisions in the store
// without the two packages importing each other.
type findingStates struct{ s *store.Store }

func (f findingStates) List(ctx context.Context) ([]detect.State, error) {
	rows, err := f.s.FindingStates(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]detect.State, 0, len(rows))
	for _, r := range rows {
		out = append(out, detect.State{Detector: r.Detector, State: r.State, AdoptedAt: r.AdoptedAt, Baseline: r.Baseline, Reason: r.Reason, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

func (f findingStates) Set(ctx context.Context, s detect.State) error {
	return f.s.SetFindingState(ctx, store.FindingState{Detector: s.Detector, State: s.State, AdoptedAt: s.AdoptedAt, Baseline: s.Baseline, Reason: s.Reason, UpdatedAt: s.UpdatedAt})
}

func (c *core) refreshedPricesPath() string { return filepath.Join(c.dataDir, "prices.json") }

// loadOverrides copies the user's price overrides from the database into the table.
func (c *core) loadOverrides(ctx context.Context) error {
	list, err := c.store.PriceOverrides(ctx)
	if err != nil {
		return err
	}
	o := make(map[string]pricing.Price, len(list))
	for _, p := range list {
		o[p.Model] = pricing.Price{Input: p.Input, Output: p.Output, CacheRead: p.CacheRead, CacheWrite5m: p.CacheWrite5m, CacheWrite1h: p.CacheWrite1h}
	}
	c.prices.SetOverrides(o)
	return nil
}

// refreshPrices downloads the upstream price list, installs it and keeps a
// copy so it survives a restart. It runs only when the user asks for it.
func (c *core) refreshPrices(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, priceListURL, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("price list: HTTP %d", resp.StatusCode)
	}
	tmp := c.refreshedPricesPath() + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if _, err := f.ReadFrom(http.MaxBytesReader(nil, resp.Body, 64<<20)); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// Parse before replacing anything: a broken download must not wipe the working list.
	in, err := os.Open(tmp)
	if err != nil {
		return err
	}
	list, err := pricing.ParseLiteLLM(in)
	in.Close()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return errors.New("price list: no usable models")
	}
	if err := os.Rename(tmp, c.refreshedPricesPath()); err != nil {
		return err
	}
	c.prices.SetRefreshed(list, time.Now())
	return nil
}

// repriceIfChanged reprices every request when the price table differs from
// the one the stored costs were computed with.
func (c *core) repriceIfChanged(ctx context.Context) error {
	fp := c.prices.Fingerprint()
	if v, ok, err := c.store.Setting(ctx, api.PriceFingerprintSetting); err != nil || (ok && v == fp) {
		return err
	}
	if err := c.store.Reprice(ctx); err != nil {
		return err
	}
	return c.store.SetSetting(ctx, api.PriceFingerprintSetting, fp)
}

// retentionCutoff is the time before which request detail is deleted.
func (c *core) retentionCutoff(ctx context.Context, now time.Time) time.Time {
	months := defaultRetentionMonths
	if v, ok, err := c.store.Setting(ctx, "retention_months"); err == nil && ok {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 120 {
			months = n
		}
	}
	return now.AddDate(0, -months, 0)
}

// pruneLoop deletes old detail once at start and then once a day.
func (c *core) pruneLoop(ctx context.Context) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		now := time.Now()
		cutoff := c.retentionCutoff(ctx, now).UnixMilli()
		if err := c.store.Prune(ctx, cutoff); err != nil && ctx.Err() == nil {
			c.log.Warn("pruning old detail failed", "err", err)
		}
		// Reviews and reports may quote the user's prompts: they go with
		// the detail, and reviews, a cache for the current week, sooner.
		if err := c.store.PruneInsight(ctx, now.Add(-reviewRetention).UnixMilli(), cutoff); err != nil && ctx.Err() == nil {
			c.log.Warn("pruning old model analysis failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func printJSON(v any) {
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
}
