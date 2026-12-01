package ingest

import (
	"context"
	"os"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
)

// LimitFile is a file outside the session roots that holds the latest
// plan-limit snapshot, such as the copy of Claude Code's status line input
// that a user's status line script saves. Ingest only reads it.
type LimitFile struct {
	// Path returns the file to read. It is asked on every poll, so a changed
	// setting applies without a restart.
	Path func(ctx context.Context) string
	// Read parses the file. A missing file is an error wrapping
	// fs.ErrNotExist.
	Read func(path string) ([]model.RateLimit, int64, error)
}

// limitStamp identifies one version of the limit file.
type limitStamp struct {
	path  string
	size  int64
	mtime int64
}

// pollLimits stores each limit file's snapshot when the file changed since
// the last good read. A file that fails to parse, usually one caught halfway
// through being rewritten, is tried again on the next poll; the stored
// values stay as they were meanwhile.
func (s *Service) pollLimits(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	if s.o.LimitFile != nil {
		s.pollLimitFile(ctx, s.o.LimitFile)
	}
	for _, lf := range s.o.ExtraLimitFiles {
		if lf != nil {
			s.pollLimitFile(ctx, lf)
		}
	}
}

func (s *Service) pollLimitFile(ctx context.Context, lf *LimitFile) {
	if ctx.Err() != nil {
		return
	}
	path := lf.Path(ctx)
	if path == "" {
		return
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	stamp := limitStamp{path, info.Size(), info.ModTime().UnixMilli()}

	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	if stamp == s.limitSeen[lf] {
		return
	}
	limits, _, err := lf.Read(path)
	if err != nil {
		if stamp != s.limitFailed[lf] {
			s.limitFailed[lf] = stamp
			s.log.Debug("ingest: limit file unreadable", "path", path, "err", err)
		}
		return
	}
	s.limitSeen[lf] = stamp
	if err := s.RecordLimits(ctx, limits); err != nil {
		s.log.Error("ingest: store limits", "path", path, "err", err)
		delete(s.limitSeen, lf)
	}
}

// RecordLimits stores readings from a plan-limit source and notifies the UI.
func (s *Service) RecordLimits(ctx context.Context, limits []model.RateLimit) error {
	if len(limits) == 0 {
		return nil
	}
	if err := s.write(ctx, func(ctx context.Context) error { return s.o.Store.Apply(ctx, store.Batch{RateLimits: limits}) }); err != nil {
		return err
	}
	s.mu.Lock()
	s.noteChangedLocked()
	s.mu.Unlock()
	return nil
}
