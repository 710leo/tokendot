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
	// trailing line without a newline is not consumed. For a
	// CursorSnapshotAdapter it is the cursor to resume from instead.
	NextOffset int64
	// UnknownTypes counts record types the adapter does not understand. They
	// are skipped, never an error.
	UnknownTypes map[string]int
}

// Adapter discovers one agent's session files. It implements either
// StreamAdapter or SnapshotAdapter to turn them into records.
type Adapter interface {
	// Name is the agent constant, e.g. AgentClaudeCode.
	Name() string
	// Version changes whenever parsing output would differ for the same
	// input. A changed version makes ingest re-read every file from zero.
	Version() int
	// Roots lists the directories to watch. Missing directories are fine.
	Roots() []string
	// Match reports whether path is one of this agent's session files.
	Match(path string) bool
}

// StreamAdapter reads an append-only log.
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
// Adapters do not touch TokenDot's database and do not compute costs.
type StreamAdapter interface {
	Adapter
	Parse(ctx context.Context, f SourceFile, r io.Reader, since int64, emit func(Record)) (ParseResult, error)
}

// CompressedAdapter is a StreamAdapter whose agent compresses its older logs,
// which gives them another name. Ingest then moves what it stored of the file
// to the new name instead of taking one file for gone and the other for new.
// Offsets always count uncompressed bytes.
type CompressedAdapter interface {
	StreamAdapter
	// OtherName returns the name the same log has in its other form, and
	// whether path itself is the compressed one.
	OtherName(path string) (other string, compressed bool)
}

// SnapshotAdapter reads a consistent view of a mutable source such as a
// SQLite database. It emits the observed records with stable IDs on each
// read, so ingest can upsert them and keep previously observed history
// across compaction and parser upgrades.
type SnapshotAdapter interface {
	Adapter
	CompanionSuffixes() []string
	ParseSnapshot(ctx context.Context, f SourceFile, emit func(Record)) (ParseResult, error)
}

// CursorSnapshotAdapter is a SnapshotAdapter whose source holds many sessions,
// such as one database for all of them, where emitting everything on every
// change would cost too much. Ingest passes back the ParseResult.NextOffset of
// the last read it stored, and the adapter emits only what changed after that
// cursor. A cursor of 0 asks for everything: on the first read, after a
// Version change, and when the file comes back after going missing. A failed
// read or store keeps the previous cursor, so nothing is skipped.
type CursorSnapshotAdapter interface {
	SnapshotAdapter
	ParseSnapshotSince(ctx context.Context, f SourceFile, cursor int64, emit func(Record)) (ParseResult, error)
}
