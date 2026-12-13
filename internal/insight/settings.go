package insight

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

// Setting keys.
const (
	settingEnabled  = "insight_enabled"
	settingSample   = "insight_sample"
	settingProvider = "insight_provider"
	settingModel    = "insight_review_model"
	settingEffort   = "insight_review_effort"
	// settingConsent records what the user confirmed sending, as
	// "<command line>|<scope>", e.g. "codex|all". Only Confirm writes it.
	settingConsent = "insight_consent"
)

// Scopes: what a run reads.
const (
	ScopeAll    = "all"
	ScopeSample = "sample"
)

const (
	// sampleAll, the default, reads every eligible session; a number from
	// minSample to maxSample reads a sample of that size instead.
	sampleAll          = "all"
	minSample          = 4
	maxSample          = 30
	defaultClaudeModel = "haiku"
)

// config is the settings as read at the start of one operation.
type config struct {
	enabled bool
	sample  int // 0 reads every eligible session
	// provider is the agent whose command line reads every session and
	// writes the report; "" picks codex, or claude when codex is missing.
	provider     string
	reviewModel  string // "" is the provider's default
	reviewEffort string // "" is the provider's own setting
	consent      string // the settingConsent value, "" when never confirmed
}

// scope names what a run with this configuration reads.
func (c config) scope() string {
	if c.sample == 0 {
		return ScopeAll
	}
	return ScopeSample
}

// consented reports whether the user confirmed sending to provider's
// command line with a scope at least as wide as the configured one. A
// different command line sends to a different company; a sample widened to
// every session sends more than was agreed. Narrowing needs no new consent.
func (c config) consented(provider string) bool {
	cli, scope, ok := strings.Cut(c.consent, "|")
	return ok && cli == commandName(provider) && (scope == ScopeAll || c.scope() == ScopeSample)
}

// providerFor resolves the command line to use, given which ones were found.
func (c config) providerFor(found map[string]bool) string {
	if c.provider != "" {
		return c.provider
	}
	if found[model.AgentCodex] || !found[model.AgentClaudeCode] {
		return model.AgentCodex
	}
	return model.AgentClaudeCode
}

// modelFor is the review model for a provider: haiku for claude unless set.
func (c config) modelFor(provider string) string {
	if c.reviewModel == "" && provider == model.AgentClaudeCode {
		return defaultClaudeModel
	}
	return c.reviewModel
}

// effortFor is the review effort for a provider, "" when the setting is one
// that command line does not accept.
func (c config) effortFor(provider string) string {
	if slices.Contains(efforts[provider], c.reviewEffort) {
		return c.reviewEffort
	}
	return ""
}

func (e *Engine) config(ctx context.Context) (config, error) {
	get := func(key string) (string, error) {
		v, ok, err := e.store.Setting(ctx, key)
		if err != nil {
			return "", fmt.Errorf("insight: setting %s: %w", key, err)
		}
		if !ok {
			return "", nil
		}
		return strings.TrimSpace(v), nil
	}
	var c config
	var err error
	var v string
	if v, err = get(settingEnabled); err != nil {
		return c, err
	}
	c.enabled, _ = strconv.ParseBool(v)

	if v, err = get(settingSample); err != nil {
		return c, err
	}
	if n, perr := strconv.Atoi(v); perr == nil && v != sampleAll {
		c.sample = min(max(n, minSample), maxSample)
	}

	if v, err = get(settingProvider); err != nil {
		return c, err
	}
	// The setting names the command line; the engine works with agent IDs.
	switch v {
	case "claude":
		c.provider = model.AgentClaudeCode
	case "codex":
		c.provider = model.AgentCodex
	}
	if c.reviewModel, err = get(settingModel); err != nil {
		return c, err
	}
	if c.reviewEffort, err = get(settingEffort); err != nil {
		return c, err
	}
	if c.consent, err = get(settingConsent); err != nil {
		return c, err
	}
	return c, nil
}
