package agy

import (
	"strconv"
	"strings"
)

type usage struct {
	modelID                           int64
	input, output, read, write, think int64
	responseID, providerID, messageID string
}

func readUsage(m message) usage {
	reasoning, reply := m.integer(9), m.integer(10)
	return usage{
		modelID: m.integer(1), input: m.integer(2), output: max(m.integer(3), reply+reasoning),
		write: m.integer(4), read: m.integer(5), think: reasoning,
		responseID: m.text(11), providerID: m.text(12), messageID: m.text(7),
	}
}

func (u usage) nonzero() bool {
	return u.input > 0 || u.output > 0 || u.read > 0 || u.write > 0
}

func (u usage) keys() []string {
	var keys []string
	for _, id := range []struct{ kind, value string }{
		{"response", u.responseID}, {"provider", u.providerID}, {"message", u.messageID},
	} {
		if id.value != "" {
			keys = append(keys, "agy:r:"+id.kind+":"+id.value)
		}
	}
	return keys
}

func (u usage) sameAttempt(other usage) bool {
	if (u.responseID != "" && u.responseID == other.responseID) ||
		(u.providerID != "" && u.providerID == other.providerID) ||
		(u.messageID != "" && u.messageID == other.messageID) {
		return true
	}
	// Only compare counters for a mirror with no ID, within a generation or
	// one of the steps it explicitly references.
	return (len(u.keys()) == 0 || len(other.keys()) == 0) &&
		(u.modelID == 0 || other.modelID == 0 || u.modelID == other.modelID) &&
		u.input == other.input && u.output == other.output &&
		u.read == other.read && u.write == other.write && u.think == other.think
}

// agy repeats the primary attempt in retry_infos. Other retries with token
// usage are separate billable attempts.
func retries(m message, fieldNum uint64, primary usage) []usage {
	var out []usage
	skippedMirror := false
	for _, f := range m {
		if f.num != fieldNum {
			continue
		}
		u := readUsage(decode(f.data).sub(2))
		if !u.nonzero() {
			continue
		}
		if !skippedMirror && primary.nonzero() && u.sameAttempt(primary) {
			skippedMirror = true
			continue
		}
		out = append(out, u)
	}
	return out
}

type label struct{ name, effort string }

func modelLabel(name, display string) label {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.TrimPrefix(strings.TrimPrefix(name, "models/"), "gemini/")
	display = strings.TrimSpace(strings.ToLower(display))
	var out label
	if base, raw, ok := strings.Cut(display, " ("); ok {
		display = base
		out.effort = effort(strings.TrimSuffix(raw, ")"))
	}
	if name == "" || strings.HasPrefix(name, "model_placeholder_") {
		if strings.HasPrefix(display, "gemini ") || strings.HasPrefix(display, "claude ") {
			name = strings.ReplaceAll(display, " ", "-")
		}
	}
	if base, tail, ok := strings.Cut(name, " ("); ok {
		name = base
		if out.effort == "" {
			out.effort = effort(strings.TrimSuffix(tail, ")"))
		}
	}
	if base, ok := strings.CutSuffix(name, "-extra-high"); ok {
		name, out.effort = base, "xhigh"
	} else if i := strings.LastIndexByte(name, '-'); i >= 0 {
		if e := effort(name[i+1:]); e != "" {
			name, out.effort = name[:i], e
		}
	}
	out.name = name
	return out
}

func effort(s string) string {
	switch s {
	case "low", "medium", "high", "xhigh", "max", "minimal":
		return s
	case "extra", "extra high", "extra-high":
		return "xhigh"
	}
	return ""
}

func (p *parser) labelFor(u usage, id int64, l label) label {
	if (u.modelID != 0 && u.modelID != id) || l.name == "" {
		if known := p.models[u.modelID]; known.name != "" {
			return known
		}
		if u.modelID != 0 {
			return label{name: "agy-model-" + strconv.FormatInt(u.modelID, 10)}
		}
	}
	if l.name == "" {
		l.name = "unknown"
	}
	return l
}
