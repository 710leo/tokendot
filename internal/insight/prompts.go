package insight

import (
	"encoding/json"
	"strings"
)

// promptVersion is part of every review's fingerprint. Change it whenever the
// review prompt or schema changes in a way that should re-read sessions.
const promptVersion = "1"

// Enumerations of the Review fields, as documented in contract.go.
var (
	outcomes      = []string{"first_try", "minor_fixes", "rework", "abandoned", "unclear"}
	reworkCauses  = []string{"spec_unclear", "model_error", "environment", "user_changed_mind", "none"}
	verifications = []string{"agent_ran", "on_request", "none", "not_applicable"}
	marks         = []string{MarkDone, MarkPartial, MarkNot, MarkNA}
	verdicts      = []string{VerdictOK, VerdictOneHabit, VerdictWeak, VerdictCostly}
	behaviorIDs   = []string{
		BehaviorStatesGoal, BehaviorGivesScope, BehaviorGivesDoneCrit, BehaviorGivesExample,
		BehaviorAlignsFirst, BehaviorPointsContext, BehaviorQuestions, BehaviorVerifiesClaims,
		BehaviorIterates, BehaviorClosesLoop, BehaviorWritesDownRules,
	}
	dimensionIDs = []string{DimPrompting, DimContext, DimTooling, DimIteration, DimWorkflow, DimQuality, DimKnowledge, DimAutonomy}
)

const reviewPromptText = `You are reviewing how a person worked with a coding agent in one session. You get a digest, not the transcript:

- "[n] user (time): ..." is a prompt the person typed, cut to 600 characters. A line with no text after the time means the text was not available.
- "agent: ..." counts the tool calls the agent made in that turn by kind; "verify" counts test, build, lint or type-check commands; "failed" counts failed tool calls. Then the turn's duration and how it ended (completed, interrupted, open).
- "agent said last: ..." is the last thing the agent wrote in that turn, cut to 300 characters.
- "(+n automation turns, ...)" are turns no person started, such as scheduled tasks or notifications.
- "... n turns omitted ..." marks turns left out of a long session.
- "events:" lists context compactions and interruptions by turn number.
- Secrets were replaced with [redacted].

Judge only from what the digest shows. If you cannot tell, use "na" for a behavior or "unclear" for the outcome. Do not guess.

Fill in:

task: one sentence saying what the person wanted, written in the language the person wrote in.

outcome:
- first_try: the agent did what was asked and the person moved on without corrections
- minor_fixes: done after small corrections or follow-ups
- rework: a substantial part had to be redone because the first attempt was wrong
- abandoned: the person gave up on the task or dropped it
- unclear: the digest does not show how it ended

rework_cause, when the outcome is rework or minor_fixes (otherwise "none"):
- spec_unclear: the request was ambiguous or incomplete
- model_error: the agent misunderstood or made a mistake
- environment: tools, tests, permissions or the environment got in the way
- user_changed_mind: the person changed what they wanted
- none

verification:
- agent_ran: the agent ran tests, a build or other checks on its own ("verify" counts above 0 without being asked)
- on_request: the person asked for a check or ran one and reported back
- none: code was changed and nothing was checked
- not_applicable: nothing that needed checking was produced

behaviors: a mark for each of the eleven behaviors below.
- mark: "done", "partial", "not" or "na" (does not apply to this session, or cannot be told from the digest).
- quote: for "done" and "partial", a short excerpt of the person's own words from a "user" line of the digest that the mark rests on, at most 120 characters, copied character for character: do not translate, paraphrase, shorten with "..." or fix typos. For "not" and "na", an empty string.

The behaviors:
- states_goal: the opening prompt says what is wanted and why, not only an action.
- gives_scope: the person states scope or constraints: which files, modules or approach, what not to touch.
- gives_done_criteria: the person says what counts as done: a test to pass, an output to match, a check to run.
- gives_example: the person gives an example, a sample, or a reference to follow (existing code, a document, a URL).
- aligns_first: for a large task (several files, a design decision, a multi-step change), the person has the agent propose a plan or agrees on the approach before the work starts. For a small task, mark "na".
- points_missing_context: the person supplies context the agent lacked or got wrong, such as where something lives, a convention, or a fact about the environment.
- questions_reasoning: the person pushes back on the agent's reasoning, plan or claim instead of accepting it.
- verifies_claims: the person checks a key claim, or asks the agent to verify or prove it.
- iterates: the person refines the result with follow-up requests instead of taking the first version.
- closes_loop: after the agent finishes, someone looks at the result: the person reviews it, tries it or reacts to it in a later prompt.
- writes_down_rules: the person turns an instruction into a lasting rule, memory, CLAUDE.md or AGENTS.md entry or skill. Mark "not" only when the same instruction is visibly repeated without that; otherwise "na".

Principles:
- A short follow-up such as "continue", "go on", "push" or "ok" is reasonable when the context is clear. Do not mark a behavior "not" because a prompt is short.
- Only the person's own words count as evidence; the agent's text only shows what happened.
- A slash command such as /review is the person's action and may count as evidence.

The digest:
<<<DIGEST
{{DIGEST}}
DIGEST>>>
`

// reviewPrompt is the prompt for reading one session.
func reviewPrompt(digestText string) string {
	return strings.Replace(reviewPromptText, "{{DIGEST}}", digestText, 1)
}

const synthesisPromptText = `You are writing a weekly review of how one person works with coding agents (Claude Code and Codex). The input below is JSON produced by a program from the person's local agent logs and from structured readings of a sample of their sessions:

- period, eligible, sampled: the 7-day period, how many sessions qualified and how many were read.
- dimensions: eight dimensions. Each has rule metrics measured from all sessions (unit "percent" is 0 to 100, "ms" is milliseconds, "count" is a count; "current" is this period, "previous" the 7 days before; null means nothing to measure) and behavior counts over the sampled sessions (done, partial, not, na; prev_done and prev_applicable come from the previous report when there is one).
- autonomy_metrics: interruptions, turn durations and human turns per session.
- outcomes: how many sampled sessions ended first_try, minor_fixes, rework, abandoned or unclear.
- sessions: the reading of each sampled session. Some have only the enumerated values; their task and quotes were withheld.

The numbers come from the program. Do not recompute them, contradict them or invent numbers that are not in the input. A behavior with few applicable sessions is weak evidence; say so rather than overreach.

Return:

highlights: an array of exactly three strings, each one short sentence: the three things most worth knowing about this period.

dimensions: one entry for each of the eight dimension IDs (prompting, context, tooling, iteration, workflow, quality, knowledge, autonomy) with:
- verdict:
  - ok: no systematic problem found
  - one_habit: mature, with one habit worth changing
  - weak: a clear weak spot
  - costly: a weak spot that caused visible rework or cost this period
- reason: one sentence that names the evidence (a metric or a behavior count). When there is too little evidence, choose ok and say that the evidence is thin.

suggestions: three to five concrete changes, most useful first. Each has text (what to do differently, in one or two sentences), dimension (one of the eight IDs) and metric (the ID of a rule metric or a behavior from the input that will show next period whether it helped).

autonomy_level: an integer from 1 to 5 describing how the person delegates, based on the autonomy metrics and the sessions:
- 1: chat-style use; the agent answers questions, the person does the work.
- 2: in-editor assistance; small edits the person drives line by line.
- 3: the agent calls tools while the person watches each step and steps in often.
- 4: the agent works on its own, often in parallel sessions, and the person reviews results.
- 5: several agents orchestrated by schedules and pipelines.

Write highlights, reasons and suggestion text in {{LANGUAGE}}. Keep IDs as they are.

Input:
<<<INPUT
{{INPUT}}
INPUT>>>
`

// Languages are the languages a report can be written in: the interface's.
var Languages = []string{"en", "zh", "zh-Hant", "ja", "ko"}

// languageNames name each language for the model.
var languageNames = map[string]string{
	"en":      "English",
	"zh":      "Simplified Chinese",
	"zh-Hant": "Traditional Chinese as written in Taiwan",
	"ja":      "Japanese",
	"ko":      "Korean",
}

// synthesisPrompt is the prompt for writing the report.
func synthesisPrompt(language string, input []byte) string {
	lang, ok := languageNames[language]
	if !ok {
		lang = languageNames["en"]
	}
	return strings.NewReplacer("{{LANGUAGE}}", lang, "{{INPUT}}", string(input)).Replace(synthesisPromptText)
}

// The schemas use only what both command lines accept, including OpenAI's
// strict structured outputs for Codex: every object closed and every property
// required, no map-shaped objects, no counts or ranges. Counts, ranges and
// cross-field rules are enforced when the answer is read.
type schema map[string]any

func str() schema                 { return schema{"type": "string"} }
func enum(values []string) schema { return schema{"type": "string", "enum": values} }
func object(props map[string]schema, order []string) schema {
	return schema{"type": "object", "additionalProperties": false, "properties": props, "required": order}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

var reviewSchema = mustJSON(func() schema {
	behaviors := map[string]schema{}
	for _, id := range behaviorIDs {
		behaviors[id] = object(map[string]schema{"mark": enum(marks), "quote": str()}, []string{"mark", "quote"})
	}
	return object(map[string]schema{
		"task":         str(),
		"outcome":      enum(outcomes),
		"rework_cause": enum(reworkCauses),
		"verification": enum(verifications),
		"behaviors":    object(behaviors, behaviorIDs),
	}, []string{"task", "outcome", "rework_cause", "verification", "behaviors"})
}())

var synthesisSchema = mustJSON(object(map[string]schema{
	"highlights":     {"type": "array", "items": str()},
	"autonomy_level": {"type": "integer"},
	"dimensions": {"type": "array", "items": object(map[string]schema{
		"id": enum(dimensionIDs), "verdict": enum(verdicts), "reason": str(),
	}, []string{"id", "verdict", "reason"})},
	"suggestions": {"type": "array", "items": object(map[string]schema{
		"text": str(), "dimension": enum(dimensionIDs), "metric": str(),
	}, []string{"text", "dimension", "metric"})},
}, []string{"highlights", "autonomy_level", "dimensions", "suggestions"}))
