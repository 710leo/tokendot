package evals

import (
	"cmp"
	"slices"
	"strings"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
)

// Sizes of a change, by the lines added and removed. Unlike the tiers these
// are fixed, and they say nothing about how the work went: a model that needs
// more tool calls or more corrections does not move its own sessions into
// another group.
const (
	SizeSmall  = "small"
	SizeMedium = "medium"
	SizeLarge  = "large"

	smallLines  = 50
	mediumLines = 400
)

// Sizes lists the sizes from the largest down, the order of every table.
var Sizes = []string{SizeLarge, SizeMedium, SizeSmall}

// sizeOf is the size of a change, "" when the lines are not known: the agent
// changed the files with shell commands only.
func sizeOf(lines int) string {
	switch {
	case lines <= 0:
		return ""
	case lines <= smallLines:
		return SizeSmall
	case lines <= mediumLines:
		return SizeMedium
	}
	return SizeLarge
}

// Kinds of files that are not a programming language.
const (
	langDocs   = "docs"
	langConfig = "config"
)

// languages maps a file extension to what the interface calls the language.
// An extension that is not listed stands for itself.
var languages = map[string]string{
	"ts": "typescript", "tsx": "typescript", "mts": "typescript", "cts": "typescript",
	"js": "javascript", "jsx": "javascript", "mjs": "javascript", "cjs": "javascript",
	"py": "python", "pyi": "python", "ipynb": "python",
	"rs": "rust", "rb": "ruby", "kt": "kotlin", "kts": "kotlin", "cs": "csharp", "fs": "fsharp",
	"c": "c", "h": "c", "cc": "cpp", "cpp": "cpp", "cxx": "cpp", "hpp": "cpp", "hh": "cpp",
	"m": "objective-c", "mm": "objective-c", "ex": "elixir", "exs": "elixir", "hs": "haskell", "pl": "perl",
	"sh": "shell", "bash": "shell", "zsh": "shell", "fish": "shell", "ps1": "powershell",
	"html": "html", "htm": "html", "css": "css", "scss": "css", "sass": "css", "less": "css",
	"tf": "terraform", "mod": "go", "sum": "go", "work": "go",
	"md": langDocs, "mdx": langDocs, "markdown": langDocs, "rst": langDocs, "adoc": langDocs, "txt": langDocs, "tex": langDocs,
	"json": langConfig, "jsonc": langConfig, "json5": langConfig, "jsonl": langConfig, "yaml": langConfig, "yml": langConfig, "toml": langConfig,
	"ini": langConfig, "conf": langConfig, "cfg": langConfig, "env": langConfig, "properties": langConfig, "xml": langConfig,
	"plist": langConfig, "lock": langConfig, "csv": langConfig, "tmpl": langConfig, "svg": langConfig,
}

// languagesOf turns how many edits touched each extension into the languages
// of the work, the most edited first. Documents and configuration come last:
// a session that wrote code and its documentation is about the code.
func languagesOf(exts map[string]int) []string {
	count := map[string]int{}
	for ext, n := range exts {
		if ext != "" {
			count[cmp.Or(languages[ext], ext)] += n
		}
	}
	out := make([]string, 0, len(count))
	for l := range count {
		out = append(out, l)
	}
	code := func(l string) int {
		if l == langDocs || l == langConfig {
			return 1
		}
		return 0
	}
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(cmp.Compare(code(a), code(b)), cmp.Compare(count[b], count[a]), cmp.Compare(a, b))
	})
	return out
}

// languageOf resolves what a user calls a language, an extension included.
func languageOf(s string) string {
	s = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "."))
	switch s {
	case "golang":
		return "go"
	case "c++":
		return "cpp"
	case "c#":
		return "csharp"
	}
	return cmp.Or(languages[s], s)
}

const (
	// approvalMS is how long reading, searching or changing a file may take
	// before the rest is taken for the agent waiting for the user's
	// permission. These calls are done in moments otherwise.
	approvalMS = 30_000
	// stallMS is how long any other call, or a model's reply, may take before
	// the rest is taken for a hang. It may also be a long build, or a
	// permission prompt nobody saw, so it is called suspected. A stretch of
	// this length with nothing recorded at all is one too: the computer slept,
	// or the session waited for something outside.
	stallMS = 600_000
)

// TimeSplit is where the time of the turns went. The parts do not overlap and
// add up to the turns' duration.
type TimeSplit struct {
	ModelMS int64 `json:"model_ms"` // the model was answering
	ToolMS  int64 `json:"tool_ms"`  // a tool was running
	// WaitingMS is time that waited for the user: a question to them, or a
	// simple file operation that took over 30 seconds, which is a permission
	// prompt.
	WaitingMS int64 `json:"waiting_ms"`
	// StalledMS is the suspected hang: the part over 10 minutes of a single
	// tool call or model reply, and every stretch of 10 minutes or more in
	// which nothing was recorded, not even by a subagent.
	StalledMS int64 `json:"stalled_ms"`
	OtherMS   int64 `json:"other_ms"` // the short gaps in between
}

func (t *TimeSplit) add(o TimeSplit) {
	t.ModelMS += o.ModelMS
	t.ToolMS += o.ToolMS
	t.WaitingMS += o.WaitingMS
	t.StalledMS += o.StalledMS
	t.OtherMS += o.OtherMS
}

// spans are what happened in a turn, by time.
type spans struct{ ask, tool, model, waiting, stalled []store.Interval }

// background is what the subagents of a session did. They mostly run inside a
// tool call of the main thread, but some go on while that waits for them.
type background []store.Interval

func (b *background) add(from, ms int64) {
	if from > 0 && ms > 0 {
		*b = append(*b, store.Interval{From: from, To: from + min(ms, stallMS)})
	}
}

func (b background) sort() {
	slices.SortFunc(b, func(x, y store.Interval) int { return cmp.Compare(x.From, y.From) })
}

// within returns the part of a sorted background that can reach into a turn.
func (b background) within(start, end int64) []store.Interval {
	at := func(ts int64) int {
		i, _ := slices.BinarySearchFunc(b, ts, func(iv store.Interval, ts int64) int { return cmp.Compare(iv.From, ts) })
		return i
	}
	return b[at(start-stallMS):max(at(end), at(start-stallMS))]
}

// call adds a tool call that started at from and took ms.
func (s *spans) call(name, kind string, from, ms int64) {
	if ms <= 0 {
		return
	}
	limit, rest := int64(stallMS), &s.stalled
	switch {
	case slices.Contains(store.AskTools, name):
		s.ask = append(s.ask, store.Interval{From: from, To: from + ms})
		return
	case kind == model.ToolRead, kind == model.ToolSearch, kind == model.ToolEdit:
		limit, rest = approvalMS, &s.waiting
	case kind == model.ToolAgent:
		limit = ms // a subagent's own calls are not looked into
	}
	capped(&s.tool, rest, from, ms, limit)
}

// reply adds a model request.
func (s *spans) reply(from, ms int64) {
	if from > 0 && ms > 0 {
		capped(&s.model, &s.stalled, from, ms, stallMS)
	}
}

func capped(work, rest *[]store.Interval, from, ms, limit int64) {
	*work = append(*work, store.Interval{From: from, To: from + min(ms, limit)})
	if ms > limit {
		*rest = append(*rest, store.Interval{From: from + limit, To: from + ms})
	}
}

// split divides the time from start to end. Where spans overlap, a question to
// the user counts first, then work of any kind: while something still runs the
// session neither waits nor hangs. b must be sorted.
func (s *spans) split(start, end int64, b background) TimeSplit {
	var got []store.Interval
	var sum int64
	part := func(list []store.Interval) int64 {
		for _, iv := range list {
			if iv.From, iv.To = max(iv.From, start), min(iv.To, end); iv.From < iv.To {
				got = append(got, iv)
			}
		}
		was := sum
		sum = store.Covered(got)
		return sum - was
	}
	var t TimeSplit
	t.WaitingMS = part(s.ask)
	t.ToolMS = part(s.tool)
	t.ModelMS = part(s.model)
	t.ToolMS += part(b.within(start, end)) // a subagent is a tool of the main thread
	t.WaitingMS += part(s.waiting)
	t.StalledMS = part(s.stalled)
	gaps := longGaps(got, start, end)
	t.StalledMS += gaps
	t.OtherMS = max(end-start, 0) - sum - gaps
	return t
}

// longGaps adds up the stretches of stallMS and more between start and end
// that no span covers. store.Covered has sorted the spans.
func longGaps(spans []store.Interval, start, end int64) int64 {
	var sum int64
	at := start
	for _, iv := range append(spans, store.Interval{From: end, To: end}) {
		if gap := iv.From - at; gap >= stallMS {
			sum += gap
		}
		at = max(at, iv.To)
	}
	return sum
}
