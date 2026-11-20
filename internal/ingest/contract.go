// Package ingest finds session files, parses them with the adapters and
// stores the results.
package ingest

// Progress is the state of the ingest loop. It is part of GET /status and is
// pushed on GET /events, so its json tags are a contract.
type Progress struct {
	// State is "backfill" while the first full scan is running, then "idle".
	State      string `json:"state"`
	FilesTotal int    `json:"files_total"`
	FilesDone  int    `json:"files_done"`
	// LastSyncAt is when a file was last parsed and stored, unix ms.
	LastSyncAt int64 `json:"last_sync_at"`
	// FileErrors counts files whose last parse failed.
	FileErrors int `json:"file_errors"`
}

// States for Progress.State.
const (
	StateBackfill = "backfill"
	StateIdle     = "idle"
)

// Event kinds delivered to subscribers.
const (
	EventProgress = "ingest"  // Progress changed
	EventChanged  = "changed" // new data was stored
)

// Event is what subscribers receive and what GET /events sends.
type Event struct {
	Kind     string   `json:"kind"`
	Progress Progress `json:"progress"`
}
