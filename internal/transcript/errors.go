package transcript

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"

	"github.com/710leo/tokendot/internal/adapter/codex"
	"github.com/710leo/tokendot/internal/adapter/opencode"
	"github.com/710leo/tokendot/internal/model"
)

// maxLine caps a line read at a stored offset. Tool results with pasted
// files run to a few megabytes; anything longer is not a line we wrote down.
const maxLine = 64 << 20

// ErrorText reads what a failed span says: the result of a failed tool call,
// or the message of an API error. id is the span's ID in the store and off
// its SrcOff. For Claude Code that is the line carrying the failure, so one
// line is read; when the line there belongs to something else (a Codex
// offset can point past the output), the file is scanned instead. found is
// false when the file does not hold the span.
func ErrorText(agent, path, id string, off int64) (text string, found bool, err error) {
	if agent == model.AgentAgy {
		c, found, err := ToolContent(agent, path, id)
		return c.Output, found && c.Output != "", err
	}
	if agent == model.AgentOpenCode {
		// One database holds every session; the offset is a message's seq.
		text, found, err := opencode.ReadSpan(context.Background(), path, id)
		return text.Error, found && text.Error != "", err
	}
	if agent == model.AgentDsh {
		// The offset of a compressed log names a frame, not a line.
		if rest, ok := strings.CutPrefix(id, "ds:err:"); ok {
			return dshError(path, rest)
		}
		c, found, err := ToolContent(agent, path, id)
		return c.Output, found, err
	}
	line, err := lineAt(path, off)
	if err != nil && !isShortRead(err) {
		return "", false, err
	}
	if text, ok := errorFromLine(agent, id, line); ok {
		return text, true, nil
	}
	if strings.HasPrefix(id, "cc:err:") {
		return claudeError(path, strings.TrimPrefix(id, "cc:err:"))
	}
	if strings.HasPrefix(id, "km:err:") {
		return kimiError(path, id)
	}
	c, found, err := ToolContent(agent, path, id)
	return c.Output, found, err
}

// isShortRead is the error of an offset at or past the end of the file.
func isShortRead(err error) bool { return err == io.EOF || err == io.ErrUnexpectedEOF }

// skip moves r past its first n bytes. A compressed file has no other way there
// than to read them.
func skip(r io.Reader, n int64) error {
	if s, ok := r.(io.Seeker); ok {
		_, err := s.Seek(n, io.SeekStart)
		return err
	}
	_, err := io.CopyN(io.Discard, r, n)
	return err
}

// lineAt returns the complete line that starts at off, without its newline.
func lineAt(path string, off int64) ([]byte, error) {
	f, err := codex.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := skip(f, off); err != nil {
		return nil, err
	}
	line, err := bufio.NewReaderSize(io.LimitReader(f, maxLine), 1<<16).ReadBytes('\n')
	if err != nil {
		// No newline: the end of the file, a line still being written, or
		// one past maxLine. None of them is a complete record.
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return line[:len(line)-1], nil
}

// errorFromLine reads the failure of span id from line, if line holds it.
func errorFromLine(agent, id string, line []byte) (string, bool) {
	if len(line) == 0 {
		return "", false
	}
	switch agent {
	case model.AgentClaudeCode:
		if uuid, ok := strings.CutPrefix(id, "cc:err:"); ok {
			return claudeErrorLine(line, uuid)
		}
		raw, ok := strings.CutPrefix(id, "cc:tool:")
		if !ok || raw == "" || !bytes.Contains(line, []byte(`"`+raw+`"`)) {
			return "", false
		}
		var rec ccSpanLine
		if json.Unmarshal(line, &rec) != nil || rec.Type != "user" {
			return "", false
		}
		for _, b := range ccBlocks(rec.Message.Content) {
			if b.Type == "tool_result" && b.ToolUseID == raw {
				return ccContentText(b.Content, false), true
			}
		}
	case model.AgentCodex:
		raw, ok := strings.CutPrefix(id, "cx:tool:")
		if !ok || raw == "" || !bytes.Contains(line, []byte(`"`+raw+`"`)) {
			return "", false
		}
		var rec cxLine
		var p cxSpanPayload
		if json.Unmarshal(line, &rec) != nil || rec.Type != "response_item" || json.Unmarshal(rec.Payload, &p) != nil || p.CallID != raw {
			return "", false
		}
		if p.Type == "function_call_output" || p.Type == "custom_tool_call_output" {
			return pretty(cxText(p.Output)), true
		}
	case model.AgentKimiCode:
		if strings.HasPrefix(id, "km:err:") {
			return kimiErrorLine(line, id)
		}
		raw, ok := strings.CutPrefix(id, "km:tool:")
		if !ok || raw == "" || !bytes.Contains(line, []byte(`"`+raw+`"`)) {
			return "", false
		}
		var rec kmLoopLine
		if json.Unmarshal(line, &rec) != nil || rec.Type != "context.append_loop_event" || rec.Event.Type != "tool.result" || rec.Event.ToolCallID != raw || rec.Event.Result == nil {
			return "", false
		}
		return pretty(rec.Event.Result.Output), true
	}
	return "", false
}

// claudeErrorLine reads an API error record. uuid is the record's uuid, or
// "@<offset>" for a record without one, whose ID is its offset.
func claudeErrorLine(line []byte, uuid string) (string, bool) {
	if !strings.HasPrefix(uuid, "@") && !bytes.Contains(line, []byte(`"`+uuid+`"`)) {
		return "", false
	}
	var rec struct {
		UUID              string `json:"uuid"`
		IsAPIErrorMessage bool   `json:"isApiErrorMessage"`
		Message           struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &rec) != nil || !rec.IsAPIErrorMessage {
		return "", false
	}
	if !strings.HasPrefix(uuid, "@") && rec.UUID != uuid {
		return "", false
	}
	return ccContentText(rec.Message.Content, false), true
}

// claudeError finds an API error record by scanning the file, or by its
// offset when it has no uuid.
func claudeError(path, uuid string) (string, bool, error) {
	if off, ok := strings.CutPrefix(uuid, "@"); ok {
		n, err := strconv.ParseInt(off, 10, 64)
		if err != nil {
			return "", false, nil
		}
		line, err := lineAt(path, n)
		if err != nil {
			if isShortRead(err) {
				err = nil
			}
			return "", false, err
		}
		text, found := claudeErrorLine(line, uuid)
		return text, found, nil
	}
	var text string
	var found bool
	needle := []byte(`"` + uuid + `"`)
	err := eachLineUntil(path, func(line []byte) bool {
		if bytes.Contains(line, needle) {
			text, found = claudeErrorLine(bytes.TrimSuffix(line, []byte("\n")), uuid)
		}
		return !found
	})
	return text, found, err
}

func kimiErrorLine(line []byte, id string) (string, bool) {
	var rec struct {
		Type         string `json:"type"`
		StepID       string `json:"stepId"`
		ErrorMessage string `json:"errorMessage"`
		Reason       string `json:"reason"`
		Error        *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(line, &rec) != nil {
		return "", false
	}
	switch rec.Type {
	case "turn.step.retrying":
		if rec.ErrorMessage == "" {
			return "", false
		}
		if stepID := kimiErrStepID(id); stepID != "" && rec.StepID != "" && rec.StepID != stepID {
			return "", false
		}
		return rec.ErrorMessage, true
	case "turn.ended":
		if rec.Reason == "failed" && rec.Error != nil && rec.Error.Message != "" {
			return rec.Error.Message, true
		}
	}
	return "", false
}

func kimiErrStepID(id string) string {
	raw, ok := strings.CutPrefix(id, "km:err:")
	if !ok || raw == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(raw, "retry:"); ok {
		if i := strings.LastIndexByte(rest, ':'); i > 0 {
			return rest[:i]
		}
		return rest
	}
	if strings.Contains(raw, ":@") {
		return ""
	}
	return raw
}

func kimiError(path, id string) (string, bool, error) {
	if _, offStr, ok := strings.Cut(id, ":@"); ok && offStr != "" {
		n, err := strconv.ParseInt(offStr, 10, 64)
		if err != nil {
			return "", false, nil
		}
		line, err := lineAt(path, n)
		if err != nil {
			if isShortRead(err) {
				err = nil
			}
			return "", false, err
		}
		text, found := kimiErrorLine(line, id)
		return text, found, nil
	}
	stepID := kimiErrStepID(id)
	if stepID == "" {
		return "", false, nil
	}
	var text string
	var found bool
	inStep := false
	stepNeedle := []byte(`"` + stepID + `"`)
	err := eachLineUntil(path, func(line []byte) bool {
		if bytes.Contains(line, []byte(`"turn.step.retrying"`)) && bytes.Contains(line, stepNeedle) {
			if msg, ok := kimiErrorLine(bytes.TrimSuffix(line, []byte("\n")), id); ok {
				text, found = msg, true
				return false
			}
		}
		if bytes.Contains(line, stepNeedle) && bytes.Contains(line, []byte(`"step.begin"`)) {
			inStep = true
			return true
		}
		if inStep && bytes.Contains(line, []byte(`"turn.ended"`)) {
			if msg, ok := kimiErrorLine(bytes.TrimSuffix(line, []byte("\n")), id); ok {
				text, found = msg, true
				return false
			}
			inStep = false
		}
		return true
	})
	return text, found, err
}
