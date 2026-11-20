package insight

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// writeReport computes the report's numbers, has the model write its text
// and puts the two together. ID, CreatedAt and Usage are set by the caller.
func (e *Engine) writeReport(ctx context.Context, p *plan, loc *time.Location, language string, cfg config, done []reviewed, rec *recorder) (Report, error) {
	metrics, err := e.ruleMetrics(ctx, p.sampling, p.now, loc)
	if err != nil {
		return Report{}, err
	}
	prev, err := e.previousStats(ctx, p.cur.to)
	if err != nil {
		return Report{}, err
	}
	stats := behaviorStats(done, prev)
	rep := Report{
		From:       p.cur.from,
		To:         p.cur.to,
		Language:   language,
		Eligible:   p.eligible,
		Sampled:    len(done),
		Highlights: []string{},
		Outcomes:   map[string]int{},
		Autonomy:   Autonomy{Metrics: metricList(metrics, dimensionMetrics[DimAutonomy])},
	}
	for _, o := range outcomes {
		rep.Outcomes[o] = 0
	}
	for _, d := range done {
		rep.Outcomes[d.r.Outcome]++
	}
	for _, id := range dimensionIDs {
		dim := Dimension{ID: id, Metrics: metricList(metrics, dimensionMetrics[id]), Behaviors: []BehaviorStat{}}
		for _, b := range dimensionBehaviors[id] {
			dim.Behaviors = append(dim.Behaviors, stats[b])
		}
		rep.Dimensions = append(rep.Dimensions, dim)
	}

	// The synthesis goes to claude when it is there, otherwise to codex.
	agent := p.synthesisAgent()
	input := synthesisInput(&rep, done, stats, agent, cfg.crossVendor, loc)
	raw, u, err := e.runner.Run(ctx, agent, "", synthesisPrompt(language, input), synthesisSchema, e.synthTimeout)
	rec.record(ctx, agent, u)
	if err != nil {
		return Report{}, fmt.Errorf("writing the report: %w", err)
	}
	known := map[string]bool{}
	for id := range metrics {
		known[id] = true
	}
	for _, id := range behaviorIDs {
		known[id] = true
	}
	syn, err := parseSynthesis(raw, known)
	if err != nil {
		return Report{}, fmt.Errorf("writing the report: %w", err)
	}
	rep.Reviewer = agent + "/" + cmp.Or(u.Model, "default")
	if syn.highlights != nil {
		rep.Highlights = syn.highlights
	}
	rep.Autonomy.Level = syn.level
	for i := range rep.Dimensions {
		v := syn.verdicts[rep.Dimensions[i].ID]
		rep.Dimensions[i].Verdict, rep.Dimensions[i].Reason = v[0], v[1]
	}
	rep.Suggestions = syn.suggestions
	if rep.Suggestions == nil {
		rep.Suggestions = []Suggestion{}
	}
	return rep, nil
}

func metricList(all map[string]RuleMetric, ids []string) []RuleMetric {
	out := make([]RuleMetric, 0, len(ids))
	for _, id := range ids {
		out = append(out, all[id])
	}
	return out
}

// prevStat is a behavior's counts in the previous report.
type prevStat struct{ done, applicable int }

// previousStats returns the behavior counts of the newest report whose
// period ended before this one's. A report of the same period, such as an
// earlier run today, is not "the previous period".
func (e *Engine) previousStats(ctx context.Context, to int64) (map[string]prevStat, error) {
	list, err := e.store.Reports(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range list {
		if m.To >= to {
			continue
		}
		row, ok, err := e.store.Report(ctx, m.ID)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		var r Report
		if err := json.Unmarshal([]byte(row.Body), &r); err != nil {
			e.log.Warn("insight: unreadable previous report", "id", m.ID, "err", err)
			return nil, nil
		}
		out := map[string]prevStat{}
		for _, d := range r.Dimensions {
			for _, b := range d.Behaviors {
				out[b.ID] = prevStat{done: b.Done, applicable: b.Applicable}
			}
		}
		return out, nil
	}
	return nil, nil
}

// behaviorStats counts each behavior over the reviewed sessions, in sampling
// order.
func behaviorStats(done []reviewed, prev map[string]prevStat) map[string]BehaviorStat {
	out := make(map[string]BehaviorStat, len(behaviorIDs))
	for _, id := range behaviorIDs {
		st := BehaviorStat{ID: id, Marks: make([]SessionMark, 0, len(done))}
		for _, d := range done {
			b := d.r.Behaviors[id]
			mark := cmp.Or(b.Mark, MarkNA)
			st.Marks = append(st.Marks, SessionMark{SessionID: d.s.id, Title: d.s.title, Mark: mark, Quote: b.Quote})
			if mark == MarkDone {
				st.Done++
			}
			if mark != MarkNA {
				st.Applicable++
			}
		}
		if p, ok := prev[id]; ok {
			st.PrevDone, st.PrevApplicable = &p.done, &p.applicable
		}
		out[id] = st
	}
	return out
}

// The synthesis input. Session titles are never sent: the model does not
// need them to write the report.
type synthInput struct {
	Period struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"period"`
	Eligible        int            `json:"eligible"`
	Sampled         int            `json:"sampled"`
	Dimensions      []synthDim     `json:"dimensions"`
	AutonomyMetrics []RuleMetric   `json:"autonomy_metrics"`
	Outcomes        map[string]int `json:"outcomes"`
	Sessions        []synthSession `json:"sessions"`
}

type synthDim struct {
	ID        string          `json:"id"`
	Metrics   []RuleMetric    `json:"metrics"`
	Behaviors []synthBehavior `json:"behaviors"`
}

type synthBehavior struct {
	ID             string `json:"id"`
	Done           int    `json:"done"`
	Partial        int    `json:"partial"`
	Not            int    `json:"not"`
	NA             int    `json:"na"`
	PrevDone       *int   `json:"prev_done"`
	PrevApplicable *int   `json:"prev_applicable"`
}

type synthSession struct {
	Agent        string               `json:"agent"`
	Task         string               `json:"task,omitempty"`
	Outcome      string               `json:"outcome"`
	ReworkCause  string               `json:"rework_cause"`
	Verification string               `json:"verification"`
	Behaviors    map[string]synthMark `json:"behaviors"`
}

type synthMark struct {
	Mark  string `json:"mark"`
	Quote string `json:"quote,omitempty"`
}

// synthesisInput builds what the model reads to write the report. The reading
// of a session from the other vendor keeps only its enumerated values unless
// the user allowed cross-vendor text: its task and quotes are the user's
// words, which would otherwise go to a vendor that never saw them.
func synthesisInput(rep *Report, done []reviewed, stats map[string]BehaviorStat, agent string, crossVendor bool, loc *time.Location) []byte {
	var in synthInput
	in.Period.From = time.UnixMilli(rep.From).In(loc).Format(time.DateOnly)
	in.Period.To = time.UnixMilli(rep.To - 1).In(loc).Format(time.DateOnly)
	in.Eligible, in.Sampled = rep.Eligible, rep.Sampled
	in.AutonomyMetrics = rep.Autonomy.Metrics
	in.Outcomes = rep.Outcomes
	for _, d := range rep.Dimensions {
		sd := synthDim{ID: d.ID, Metrics: d.Metrics, Behaviors: []synthBehavior{}}
		for _, b := range d.Behaviors {
			sb := synthBehavior{ID: b.ID, PrevDone: b.PrevDone, PrevApplicable: b.PrevApplicable}
			for _, m := range stats[b.ID].Marks {
				switch m.Mark {
				case MarkDone:
					sb.Done++
				case MarkPartial:
					sb.Partial++
				case MarkNot:
					sb.Not++
				default:
					sb.NA++
				}
			}
			sd.Behaviors = append(sd.Behaviors, sb)
		}
		in.Dimensions = append(in.Dimensions, sd)
	}
	for _, d := range done {
		withText := d.s.agent == agent || crossVendor
		ss := synthSession{Agent: d.s.agent, Outcome: d.r.Outcome, ReworkCause: d.r.ReworkCause, Verification: d.r.Verification,
			Behaviors: map[string]synthMark{}}
		if withText {
			ss.Task = d.r.Task
		}
		for _, id := range behaviorIDs {
			b := d.r.Behaviors[id]
			m := synthMark{Mark: cmp.Or(b.Mark, MarkNA)}
			if withText {
				m.Quote = b.Quote
			}
			ss.Behaviors[id] = m
		}
		in.Sessions = append(in.Sessions, ss)
	}
	b, _ := json.MarshalIndent(in, "", " ")
	return b
}
