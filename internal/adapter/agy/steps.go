package agy

import (
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

func turnID(key string) string { return "agy:t:" + key }

func (p *parser) linkTurns() (map[int64]*step, []*model.Turn) {
	steps := make(map[int64]*step, len(p.steps))
	var turns []*model.Turn
	var current *model.Turn
	for _, st := range p.steps {
		steps[st.index] = st
		p.noteTime(st.created)
		p.noteTime(st.completed)
		if st.typ == userInput && st.created > 0 {
			current = &model.Turn{
				ID: turnID(st.key), SessionID: p.session.ID, Agent: model.AgentAgy, StartedAt: st.created,
				Origin: p.origin(st), Ended: model.TurnOpen, PromptChars: st.promptChars,
			}
			turns = append(turns, current)
		}
		st.turn = current
		if current == nil || st.typ == userInput || (st.typ != plannerResponse && st.tool == "") {
			continue
		}
		switch {
		case st.status == statusCanceled || st.status == statusInterrupt:
			current.Ended = model.TurnInterrupted
		case st.typ == plannerResponse && st.status == statusDone:
			current.Ended = model.TurnCompleted
		default:
			current.Ended = model.TurnOpen
		}
		current.DurationMS = nil
		if end := firstNumber(st.completed, st.finished); end >= current.StartedAt && current.Ended != model.TurnOpen {
			dur := end - current.StartedAt
			current.DurationMS = &dur
		}
	}
	return steps, turns
}

func toolKind(name string) string {
	switch name {
	case "read_file", "view_file", "list_dir":
		return model.ToolRead
	case "grep", "grep_search", "find_by_name", "glob":
		return model.ToolSearch
	case "edit_file", "write_file", "write_to_file", "replace_file_content", "apply_patch":
		return model.ToolEdit
	case "run_command", "command_status", "send_command_input":
		return model.ToolExec
	case "search_web", "read_url_content", "web_search":
		return model.ToolWeb
	case "spawn_subagent", "manage_task":
		return model.ToolAgent
	}
	if strings.HasPrefix(name, "mcp__") {
		return model.ToolMCP
	}
	return model.ToolOther
}

func (p *parser) toolCall(st *step) (model.ToolCall, bool) {
	if st.tool == "" || st.created == 0 {
		return model.ToolCall{}, false
	}
	t := model.ToolCall{
		ID: "agy:tool:" + firstText(st.toolID, st.key), SessionID: p.session.ID,
		TS: st.created, Name: st.tool, Kind: toolKind(st.tool), Origin: p.origin(st),
		Model: p.models[st.modelID].name, InputHash: st.inputHash, Exts: st.exts,
	}
	if st.status == statusDone {
		t.LinesAdded, t.LinesRemoved = st.added, st.removed
	}
	if st.turn != nil {
		t.TurnID = st.turn.ID
	}
	if st.status == statusDone || st.status == statusError {
		ok := st.status == statusDone
		t.OK = &ok
	}
	if st.completed >= st.created {
		dur := st.completed - st.created
		t.DurationMS = &dur
	}
	return t, true
}

func promptText(m message) string {
	user := m.sub(19) // CortexStep.user_input
	return firstText(user.text(2), user.text(1))
}
