package insight

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

// Setting keys, docs/implementation-plan.md §14.7.
const (
	settingEnabled     = "insight_enabled"
	settingSample      = "insight_sample"
	settingModelClaude = "insight_review_model_claude"
	settingModelCodex  = "insight_review_model_codex"
	settingCrossVendor = "insight_cross_vendor"
)

const (
	defaultSample      = 12
	minSample          = 4
	maxSample          = 30
	defaultClaudeModel = "haiku"
)

// config is the settings as read at the start of one operation.
type config struct {
	enabled     bool
	sample      int
	reviewModel map[string]string // agent -> model; "" is the agent's default
	crossVendor bool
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
	if v, err = get(settingCrossVendor); err != nil {
		return c, err
	}
	c.crossVendor, _ = strconv.ParseBool(v)

	if v, err = get(settingSample); err != nil {
		return c, err
	}
	c.sample = defaultSample
	if n, perr := strconv.Atoi(v); perr == nil {
		c.sample = min(max(n, minSample), maxSample)
	}

	c.reviewModel = map[string]string{}
	if v, err = get(settingModelClaude); err != nil {
		return c, err
	}
	if v == "" {
		v = defaultClaudeModel
	}
	c.reviewModel[model.AgentClaudeCode] = v
	if v, err = get(settingModelCodex); err != nil {
		return c, err
	}
	c.reviewModel[model.AgentCodex] = v
	return c, nil
}
