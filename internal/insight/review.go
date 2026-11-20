package insight

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

const maxQuoteChars = 120

// rawReview is the model's answer before validation. Pointers tell a missing
// field from an empty one.
type rawReview struct {
	Task         *string                 `json:"task"`
	Outcome      *string                 `json:"outcome"`
	ReworkCause  *string                 `json:"rework_cause"`
	Verification *string                 `json:"verification"`
	Behaviors    map[string]BehaviorMark `json:"behaviors"`
}

// parseReview checks the model's reading of a session beyond what the schema
// enforces. An answer that is not the expected shape fails; values outside
// their enumerations are replaced, and a quote that is not in the prompts
// that were sent is dropped, because the model must not invent one.
func parseReview(raw json.RawMessage, prompts []string) (Review, error) {
	var in rawReview
	if err := json.Unmarshal(raw, &in); err != nil {
		return Review{}, fmt.Errorf("insight: review does not match the schema: %w", err)
	}
	if in.Outcome == nil || in.Behaviors == nil {
		return Review{}, errors.New("insight: review does not match the schema: outcome or behaviors missing")
	}
	r := Review{
		Task:         strings.TrimSpace(deref(in.Task)),
		Outcome:      oneOf(deref(in.Outcome), outcomes, "unclear"),
		ReworkCause:  oneOf(deref(in.ReworkCause), reworkCauses, "none"),
		Verification: oneOf(deref(in.Verification), verifications, "not_applicable"),
		Behaviors:    make(map[string]BehaviorMark, len(behaviorIDs)),
	}
	for _, id := range behaviorIDs {
		b, ok := in.Behaviors[id]
		if !ok {
			r.Behaviors[id] = BehaviorMark{Mark: MarkNA}
			continue
		}
		b.Mark = oneOf(b.Mark, marks, MarkNA)
		if b.Mark == MarkDone || b.Mark == MarkPartial {
			b.Quote = checkQuote(b.Quote, prompts)
		} else {
			b.Quote = ""
		}
		r.Behaviors[id] = b
	}
	return r, nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func oneOf(v string, allowed []string, fallback string) string {
	v = strings.TrimSpace(v)
	if slices.Contains(allowed, v) {
		return v
	}
	return fallback
}

// quoteTrim is what a model tends to put around a quote.
const quoteTrim = " \"'“”‘’「」『』…."

// checkQuote returns the quote cut to 120 characters, or "" when it does not
// occur in any of the prompts. Whitespace is compared collapsed, as the
// digest shows it, and surrounding quotation marks and ellipses are ignored.
func checkQuote(q string, prompts []string) string {
	q = strings.Trim(strings.Join(strings.Fields(q), " "), quoteTrim)
	if q == "" {
		return ""
	}
	if r := []rune(q); len(r) > maxQuoteChars {
		q = strings.TrimRight(string(r[:maxQuoteChars]), " ")
	}
	for _, p := range prompts {
		if strings.Contains(p, q) {
			return q
		}
	}
	return ""
}

// rawSynthesis is the model's report text before validation.
type rawSynthesis struct {
	Highlights    []string `json:"highlights"`
	AutonomyLevel *float64 `json:"autonomy_level"`
	Dimensions    []struct {
		ID      string `json:"id"`
		Verdict string `json:"verdict"`
		Reason  string `json:"reason"`
	} `json:"dimensions"`
	Suggestions []Suggestion `json:"suggestions"`
}

// synthesis is the validated model part of a report.
type synthesis struct {
	highlights  []string
	level       int
	verdicts    map[string][2]string // dimension -> verdict, reason
	suggestions []Suggestion
}

const (
	maxHighlights  = 3
	maxSuggestions = 5
)

// parseSynthesis checks the report text. Unknown dimensions are dropped, an
// unknown verdict is left empty rather than guessed, the autonomy level is
// clamped to 1..5, and a suggestion's metric must name a metric or a
// behavior of the report.
func parseSynthesis(raw json.RawMessage, knownMetrics map[string]bool) (synthesis, error) {
	var in rawSynthesis
	if err := json.Unmarshal(raw, &in); err != nil {
		return synthesis{}, fmt.Errorf("insight: report does not match the schema: %w", err)
	}
	if in.Dimensions == nil || in.AutonomyLevel == nil {
		return synthesis{}, errors.New("insight: report does not match the schema: dimensions or autonomy_level missing")
	}
	out := synthesis{verdicts: map[string][2]string{}}
	for _, h := range in.Highlights {
		if h = strings.TrimSpace(h); h != "" && len(out.highlights) < maxHighlights {
			out.highlights = append(out.highlights, h)
		}
	}
	out.level = int(min(max(math.Round(*in.AutonomyLevel), 1), 5))
	for _, d := range in.Dimensions {
		if !slices.Contains(dimensionIDs, d.ID) {
			continue
		}
		if _, dup := out.verdicts[d.ID]; dup {
			continue
		}
		out.verdicts[d.ID] = [2]string{oneOf(d.Verdict, verdicts, ""), strings.TrimSpace(d.Reason)}
	}
	for _, s := range in.Suggestions {
		s.Text = strings.TrimSpace(s.Text)
		if s.Text == "" || !slices.Contains(dimensionIDs, s.Dimension) {
			continue
		}
		if !knownMetrics[s.Metric] {
			s.Metric = ""
		}
		if len(out.suggestions) < maxSuggestions {
			out.suggestions = append(out.suggestions, s)
		}
	}
	return out, nil
}
