package model

import (
	"context"
	"io"
)

// SourceFile is one session file on disk.
type SourceFile struct {
	Path  string
	Agent string
}

// ParseResult is what Adapter.Parse learned about the file as a whole.
type ParseResult struct {
	// NextOffset is the byte offset just past the last complete line. A
	// trailing line without a newline is not consumed.
	NextOffset int64
	// UnknownTypes counts record types the adapter does not understand. They
	// are skipped, never an error.
	UnknownTypes map[string]int
}

// Adapter turns one agent's session files into records.
//
// Parse always reads r from the start so it can rebuild its state in memory,
// but it calls emit only for records that were created or changed by lines at
// byte offset >= since. With since == 0 it emits everything. Emitting the same
// record again with identical content must be harmless: every record has a
// stable ID and the store upserts.
//
// Parse must tolerate malformed lines (skip them), unknown record types
// (count them in ParseResult.UnknownTypes) and a truncated last line (leave
// it for the next run). It returns an error only when r cannot be read.
//
// Adapters do not touch the database and do not compute costs.
type Adapter interface {
	// Name is the agent constant, e.g. AgentClaudeCode.
	Name() string
	// Version changes whenever parsing output would differ for the same
	// input. A changed version makes ingest re-read every file from zero.
	Version() int
	// Roots lists the directories to watch. It honors CLAUDE_CONFIG_DIR and
	// CODEX_HOME. Missing directories are fine.
	Roots() []string
	// Match reports whether path is one of this agent's session files.
	Match(path string) bool
	Parse(ctx context.Context, f SourceFile, r io.Reader, since int64, emit func(Record)) (ParseResult, error)
}
