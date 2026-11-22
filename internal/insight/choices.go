package insight

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// What the settings page offers for each command line (implementation-plan.md §14.4).
var (
	// claudeAliases are the names `claude --model` resolves to its latest
	// models (claude 2.1.311 --help); haiku is the review default.
	claudeAliases = []string{"haiku", "sonnet", "opus", "fable"}
	// efforts are the reasoning efforts each command line accepts: claude's
	// --effort (2.1.311) and codex's model_reasoning_effort (0.170.0).
	efforts = map[string][]string{
		model.AgentClaudeCode: {"low", "medium", "high", "xhigh", "max"},
		model.AgentCodex:      {"low", "medium", "high", "xhigh"},
	}
)

// withChoices adds the settings page's choices to a command line's state.
func withChoices(c AgentCLI, used []string) AgentCLI {
	c.Efforts = efforts[c.Agent]
	switch c.Agent {
	case model.AgentClaudeCode:
		c.Models = append(slices.Clone(claudeAliases), used...)
		c.DefaultModel = defaultClaudeModel
	case model.AgentCodex:
		c.Models = slices.Clone(used)
		c.DefaultModel = codexConfig(codexModelKey)
		c.DefaultEffort = codexConfig(codexEffortKey)
	}
	if c.Models == nil {
		c.Models = []string{}
	}
	return c
}

// usedModels is, per agent, the models of its own requests since a time, most
// requests first. It reads the hourly rollup, which stays small.
func usedModels(ctx context.Context, q querier, since time.Time) (map[string][]string, error) {
	type row struct {
		model string
		n     int64
	}
	byAgent := map[string][]row{}
	err := q.each(ctx, `SELECT agent, model, SUM(requests) FROM rollup_hourly
		WHERE hour >= ? AND origin != ? AND kind = ? GROUP BY 1, 2`,
		[]any{since.UnixMilli(), string(model.OriginTokenDot), string(model.KindMessage)},
		func(scan func(...any) error) error {
			var agent string
			var r row
			if err := scan(&agent, &r.model, &r.n); err != nil {
				return err
			}
			if r.model != "" && r.model != "unknown" {
				byAgent[agent] = append(byAgent[agent], r)
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for agent, rows := range byAgent {
		slices.SortFunc(rows, func(a, b row) int { return cmp.Or(cmp.Compare(b.n, a.n), cmp.Compare(a.model, b.model)) })
		for _, r := range rows {
			out[agent] = append(out[agent], r.model)
		}
	}
	return out, nil
}
