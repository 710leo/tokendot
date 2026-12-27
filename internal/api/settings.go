package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/710leo/tokendot/internal/adapter/claudecode"
	"github.com/710leo/tokendot/internal/evals"
	"github.com/710leo/tokendot/internal/insight"
	"github.com/710leo/tokendot/internal/model"
)

// settingRules are the settings the interface may read and write, each with
// the check its value must pass on PUT (nil accepts any string). Other keys in
// the settings table, such as the retention cutoff, belong to the core.
var settingRules = map[string]func(string) error{
	"language":                oneOfValue(append([]string{""}, insight.Languages...)...),
	"theme":                   oneOfValue("", "light", "dark"),
	"tray_hidden_limits":      trayHiddenLimits,
	"retention_months":        intRange(1, 120),
	"codex_human_originators": nil,
	"insight_enabled":         oneOfValue("true", "false"),
	"insight_sample":          allOr(intRange(4, 30)),
	"insight_provider":        oneOfValue("", "codex", "claude"),
	"insight_review_model":    nil,
	"insight_review_effort":   oneOfValue("", "low", "medium", "high", "xhigh", "max"),
	evals.SettingJudge:        evals.CheckJudge,
	"claude_statusline_file":  statuslineFile,
	"codex_reset_forecast":    oneOfValue("", "true", "false"),
	geminiResetSetting:        oneOfValue("", "true", "false"),
	kimiQuotaSetting:          oneOfValue("", "true", "false"),
	updateCheckSetting:        oneOfValue("", "true", "false"),
	updateDownloadSetting:     oneOfValue("", "true", "false"),
}

// settingKeys is settingRules' keys in a stable order, for reads and messages.
var settingKeys = func() []string {
	keys := make([]string, 0, len(settingRules))
	for k := range settingRules {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}()

// An empty list leaves every available agent visible in the tray.
func trayHiddenLimits(v string) error {
	if v == "" {
		return nil
	}
	seen := make(map[string]bool)
	for agent := range strings.SplitSeq(v, ",") {
		switch agent {
		case model.AgentCodex, model.AgentClaudeCode, model.AgentAgy, model.AgentKimiCode:
		default:
			return errors.New("unknown quota agent")
		}
		if seen[agent] {
			return errors.New("duplicate quota agent")
		}
		seen[agent] = true
	}
	return nil
}

func oneOfValue(allowed ...string) func(string) error {
	return func(v string) error {
		if slices.Contains(allowed, v) {
			return nil
		}
		quoted := make([]string, len(allowed))
		for i, a := range allowed {
			quoted[i] = strconv.Quote(a)
		}
		return errors.New("must be one of " + strings.Join(quoted, ", "))
	}
}

// statuslineFile accepts "" (the default), an absolute path or one starting
// with "~/": whatever claudecode.StatuslinePath, which reads the value,
// resolves to an absolute path on this system.
func statuslineFile(v string) error {
	if claudecode.ValidStatuslineSetting(v) {
		return nil
	}
	return errors.New(`must be empty, an absolute path or a path starting with "~/"`)
}

// allOr accepts "all" or what check accepts.
func allOr(check func(string) error) func(string) error {
	return func(v string) error {
		if v == "all" || check(v) == nil {
			return nil
		}
		return fmt.Errorf(`must be "all" or %s`, strings.TrimPrefix(check(v).Error(), "must be "))
	}
}

func intRange(lo, hi int) func(string) error {
	return func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n < lo || n > hi {
			return fmt.Errorf("must be an integer from %d to %d", lo, hi)
		}
		return nil
	}
}

func (s *server) getSettings(w http.ResponseWriter, r *http.Request) {
	s.writeSettings(w, r)
}

// writeSettings responds with the whitelisted settings that have a value.
// Unset keys are left out so the frontend applies its own defaults.
func (s *server) writeSettings(w http.ResponseWriter, r *http.Request) {
	out := make(map[string]string, len(settingKeys))
	for _, k := range settingKeys {
		v, ok, err := s.Store.Setting(r.Context(), k)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if ok {
			out[k] = v
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) putSettings(w http.ResponseWriter, r *http.Request) {
	var in map[string]string
	if err := decodeBody(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	// Check every key and value before writing any, so a bad request changes
	// nothing.
	var unknown []string
	for k := range in {
		if _, ok := settingRules[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		s.fail(w, r, badRequest("unknown setting %s; allowed: %s",
			strings.Join(unknown, ", "), strings.Join(settingKeys, ", ")))
		return
	}
	for _, k := range settingKeys {
		v, ok := in[k]
		if check := settingRules[k]; ok && check != nil {
			if err := check(v); err != nil {
				s.fail(w, r, badRequest("%s %v", k, err))
				return
			}
		}
	}
	for _, k := range settingKeys {
		v, ok := in[k]
		if !ok {
			continue
		}
		if err := s.Store.SetSetting(r.Context(), k, v); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.writeSettings(w, r)
}
