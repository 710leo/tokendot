package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/project"
	"github.com/710leo/tokendot/internal/store"
)

// job is one file that discovery found changed.
type job struct {
	ad    model.Adapter
	path  string
	size  int64
	mtime int64 // unix ms
	stamp string
	prev  store.FileState
	known bool   // prev came from the store
	from  string // the name prev is stored under, when the agent has renamed the file since
}

// renamed takes over what is stored of a file under the name it had before the
// agent compressed it, or before it unpacked it again.
func (j *job) renamed(prev store.FileState) {
	j.from = prev.Path
	j.prev, j.known = prev, true
	j.prev.Path = j.path
}

// otherName is the name of the same log in its other form, or "".
func otherName(ad model.Adapter, path string) (other string, compressed bool) {
	if c, ok := ad.(model.CompressedAdapter); ok {
		return c.OtherName(path)
	}
	return "", false
}

// changed reports whether the file needs another look. A file that came back
// after being marked missing counts as changed so its row stops saying missing.
func (j job) changed() bool {
	return !j.known || j.from != "" ||
		j.prev.ParserVersion != j.ad.Version() ||
		j.prev.MissingSince != 0 ||
		j.size != j.prev.Size ||
		j.mtime != j.prev.MtimeMS ||
		j.stamp != j.prev.Stamp ||
		(j.stamp != "" && j.prev.LastError != "") // a SQLite lock can clear without changing either file
}

// resetReason says why the stored data of a known file must be thrown away
// before reading it again, or "" when an incremental read is fine.
func (j job) resetReason() string {
	switch {
	case !j.known || j.stamp != "":
		return ""
	case j.prev.ParserVersion != j.ad.Version():
		return "parser version changed"
	case j.size < j.prev.Size || j.size < j.prev.CommittedOff:
		return "file shrank"
	}
	return ""
}

func (j *job) stat(info fs.FileInfo) {
	j.size, j.mtime = info.Size(), info.ModTime().UnixMilli()
	ad, snapshot := j.ad.(model.SnapshotAdapter)
	if !snapshot {
		return
	}
	j.stamp = strconv.FormatInt(info.ModTime().UnixNano(), 10)
	for _, suffix := range ad.CompanionSuffixes() {
		info, err := os.Lstat(j.path + suffix)
		j.stamp += ":"
		// SQLite can create an empty WAL when opening a read-only connection.
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			j.stamp += fmt.Sprintf("%d/%d", info.Size(), info.ModTime().UnixNano())
		}
	}
}

// SyncOnce does one full pass over every root: parse what changed, store it,
// mark vanished files missing, read the limit file. It returns when the pass
// is complete.
func (s *Service) SyncOnce(ctx context.Context) error {
	if err := s.pass(ctx, false); err != nil {
		return err
	}
	s.pollLimits(ctx)
	return nil
}

// pass is one full discovery and sync. With backfill set it drives the
// backfill progress.
func (s *Service) pass(ctx context.Context, backfill bool) error {
	s.passMu.Lock()
	defer s.passMu.Unlock()
	if backfill {
		s.startBackfill()
	}

	// One Files call serves both the change check and missing detection, so
	// a pass over thousands of unchanged files costs one query.
	states, err := s.o.Store.Files(ctx)
	if err != nil {
		return fmt.Errorf("list files: %w", err)
	}
	known := make(map[string]store.FileState, len(states))
	for _, st := range states {
		known[st.Path] = st
	}
	jobs, seen := s.discover(known)

	errs := map[string]bool{}
	for _, st := range states {
		if st.LastError != "" && seen[st.Path] {
			errs[st.Path] = true
		}
	}
	s.setErrors(errs)
	s.markVanished(ctx, states, seen)

	if backfill {
		s.setTotal(len(jobs))
	}
	ch := make(chan job)
	var wg sync.WaitGroup
	for range min(s.o.Workers, len(jobs)) {
		wg.Go(func() {
			for j := range ch {
				s.syncFile(ctx, j)
				if backfill {
					s.fileDone()
				}
			}
		})
	}
feed:
	for _, j := range jobs {
		select {
		case ch <- j:
		case <-ctx.Done():
			break feed
		}
	}
	close(ch)
	wg.Wait()
	return ctx.Err()
}

// dirSkipper is an optional Adapter extension for skipping subdirectories that
// never contain session files.
type dirSkipper interface {
	SkipDir(path string) bool
}

// discover walks every root and returns the matching files that changed
// since they were stored, and the set of all matching files.
func (s *Service) discover(known map[string]store.FileState) ([]job, map[string]bool) {
	var jobs []job
	seen := map[string]bool{}
	for _, ad := range s.o.Adapters {
		skipper, _ := ad.(dirSkipper)
		for _, root := range ad.Roots() {
			walk(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				if d.IsDir() {
					if path != root && skipper != nil && skipper.SkipDir(path) {
						return filepath.SkipDir
					}
					return nil
				}
				if !d.Type().IsRegular() || seen[path] || !ad.Match(path) {
					return nil
				}
				// The plain form sorts first, and counts while both are there.
				other, compressed := otherName(ad, path)
				if compressed && seen[other] {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					return nil // removed while walking
				}
				seen[path] = true
				prev, ok := known[path]
				j := job{ad: ad, path: path, prev: prev, known: ok}
				if was, ok := known[other]; ok && !j.known {
					j.renamed(was)
					seen[other] = true // not gone
				}
				j.stat(info)
				if j.changed() {
					jobs = append(jobs, j)
				}
				return nil
			})
		}
	}
	return jobs, seen
}

// markVanished marks stored files that are gone from disk. It asks the file
// system rather than trusting the walk, so an unreadable directory does not
// turn its whole subtree missing. Files of agents without an adapter here
// are left alone.
func (s *Service) markVanished(ctx context.Context, states []store.FileState, seen map[string]bool) {
	agents := map[string]bool{}
	for _, ad := range s.o.Adapters {
		agents[ad.Name()] = true
	}
	for _, st := range states {
		if ctx.Err() != nil {
			return
		}
		if seen[st.Path] || st.MissingSince != 0 || !agents[st.Agent] {
			continue
		}
		if _, err := os.Lstat(st.Path); errors.Is(err, fs.ErrNotExist) {
			s.markMissing(ctx, st.Path)
		}
	}
}

func (s *Service) markMissing(ctx context.Context, path string) {
	err := s.write(ctx, func(ctx context.Context) error {
		return s.o.Store.MarkMissing(ctx, path, time.Now().UnixMilli())
	})
	if err != nil {
		s.log.Error("ingest: mark missing", "path", path, "err", err)
		return
	}
	s.log.Info("ingest: file gone", "path", path)
	s.fileGone(path)
}

// syncPath syncs one file the watcher reported, if it changed.
func (s *Service) syncPath(ctx context.Context, path string) {
	ad := s.adapterFor(path)
	if ad == nil {
		return
	}
	s.passMu.Lock()
	defer s.passMu.Unlock()

	prev, known, err := s.o.Store.File(ctx, path)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("ingest: read file state", "path", path, "err", err)
		}
		return
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if known && prev.MissingSince == 0 {
			s.markMissing(ctx, path)
		}
		return
	case err != nil:
		s.log.Warn("ingest: stat", "path", path, "err", err)
		return
	case !info.Mode().IsRegular():
		return
	}
	j := job{ad: ad, path: path, prev: prev, known: known}
	if other, compressed := otherName(ad, path); other != "" && !known {
		if _, err := os.Lstat(other); err == nil && compressed {
			return // still there; the next pass sees when it is gone
		}
		was, ok, err := s.o.Store.File(ctx, other)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Error("ingest: read file state", "path", other, "err", err)
			}
			return
		}
		if ok {
			j.renamed(was)
		}
	}
	j.stat(info)
	if j.changed() {
		s.syncFile(ctx, j)
	}
}

func (s *Service) adapterFor(path string) model.Adapter {
	for _, ad := range s.o.Adapters {
		if ad.Match(path) {
			return ad
		}
	}
	return nil
}

// watchPath routes events on a companion (e.g. a SQLite WAL) to its source.
func (s *Service) watchPath(path string) string {
	for _, ad := range s.o.Adapters {
		if ad.Match(path) {
			return path
		}
		if snapshot, ok := ad.(model.SnapshotAdapter); ok {
			for _, suffix := range snapshot.CompanionSuffixes() {
				if main, ok := strings.CutSuffix(path, suffix); ok && ad.Match(main) {
					return main
				}
			}
		}
	}
	return ""
}

// syncFile reads one changed file and stores what it yields. Failures are
// recorded on the file's row and never returned: one bad file must not stop
// a pass.
func (s *Service) syncFile(ctx context.Context, j job) {
	if ctx.Err() != nil {
		return
	}
	ad := j.ad
	prev := j.prev
	if !j.known {
		prev = store.FileState{Path: j.path, Agent: ad.Name(), ParserVersion: ad.Version()}
	}

	f, err := os.Open(j.path)
	if errors.Is(err, fs.ErrNotExist) {
		if j.known && prev.MissingSince == 0 {
			s.markMissing(ctx, j.path)
		}
		return
	}
	if err != nil {
		s.fail(ctx, j, prev, fmt.Errorf("open: %w", err))
		return
	}
	defer f.Close()

	// Record the state before reading, so concurrent writes are picked up on
	// the next pass. The stream read is capped at the same size.
	if info, err := f.Stat(); err == nil {
		j.stat(info)
	}
	if j.from != "" {
		if err := s.write(ctx, func(ctx context.Context) error { return s.o.Store.RenameFile(ctx, j.from, j.path) }); err != nil {
			s.log.Error("ingest: rename file", "path", j.path, "err", err)
			return
		}
	}
	reason := j.resetReason()
	if reason != "" {
		prev.CommittedOff, prev.ParserVersion = 0, ad.Version()
	}
	// A snapshot cursor is kept across parser versions only when the parser
	// stayed the same, and a file that came back may be another file.
	if _, ok := ad.(model.CursorSnapshotAdapter); ok && (prev.ParserVersion != ad.Version() || prev.MissingSince != 0) {
		prev.CommittedOff = 0
	}

	b, res, err := s.parse(ctx, ad, f, j.size, prev.CommittedOff)
	if err != nil {
		s.fail(ctx, j, prev, fmt.Errorf("parse: %w", err))
		return
	}
	// Only now: what is stored of a file that cannot be read any more stays.
	if reason != "" {
		s.log.Info("ingest: rereading file", "path", j.path, "reason", reason)
		if err := s.write(ctx, func(ctx context.Context) error { return s.o.Store.ResetFile(ctx, j.path) }); err != nil {
			s.fail(ctx, j, prev, fmt.Errorf("reset: %w", err))
			return
		}
		prev = store.FileState{Path: j.path, Agent: ad.Name(), ParserVersion: ad.Version()}
	}
	// The row is saved whole, so an append that emits no session keeps the
	// session ID found earlier.
	b.File = store.FileState{
		Path:          j.path,
		Agent:         ad.Name(),
		SessionID:     prev.SessionID,
		Size:          j.size,
		MtimeMS:       j.mtime,
		Stamp:         j.stamp,
		CommittedOff:  res.NextOffset,
		ParserVersion: ad.Version(),
		UnknownTypes:  res.UnknownTypes,
	}
	if len(b.Sessions) > 0 {
		b.File.SessionID = b.Sessions[0].ID
	}
	stored := hasRecords(b)
	if err := s.write(ctx, func(ctx context.Context) error { return s.o.Store.Apply(ctx, b) }); err != nil {
		s.fail(ctx, j, prev, fmt.Errorf("apply: %w", err))
		return
	}
	s.fileStored(j.path, stored)
}

// parse collects the adapter's records into a batch with costs and projects
// filled in.
func (s *Service) parse(ctx context.Context, ad model.Adapter, f *os.File, size, since int64) (store.Batch, model.ParseResult, error) {
	var b store.Batch
	src := model.SourceFile{Path: f.Name(), Agent: ad.Name()}
	emit := func(r model.Record) {
		switch v := r.(type) {
		case model.Session:
			b.Sessions = append(b.Sessions, v)
		case model.Request:
			b.Requests = append(b.Requests, v)
		case model.Turn:
			b.Turns = append(b.Turns, v)
		case model.ToolCall:
			b.ToolCalls = append(b.ToolCalls, v)
		case model.SessionEvent:
			b.Events = append(b.Events, v)
		case model.ReportedCost:
			b.Reported = append(b.Reported, v)
		case model.RateLimit:
			b.RateLimits = append(b.RateLimits, v)
		default:
			s.log.Warn("ingest: adapter emitted an unsupported record", "agent", ad.Name(), "type", fmt.Sprintf("%T", r))
		}
	}
	var res model.ParseResult
	var err error
	switch parser := ad.(type) {
	case model.StreamAdapter:
		res, err = parser.Parse(ctx, src, io.LimitReader(f, size), since, emit)
	case model.CursorSnapshotAdapter:
		res, err = parser.ParseSnapshotSince(ctx, src, since, emit)
	case model.SnapshotAdapter:
		res, err = parser.ParseSnapshot(ctx, src, emit)
	default:
		err = fmt.Errorf("agent %s has no parser", ad.Name())
	}
	if err != nil {
		return store.Batch{}, res, err
	}
	if s.o.Prices != nil {
		for i := range b.Requests {
			b.Requests[i].CostUSD = s.o.Prices.Cost(b.Requests[i])
		}
	}
	if s.o.Resolve != nil {
		for _, sess := range b.Sessions {
			if sess.Cwd == "" {
				continue
			}
			if _, done := b.Projects[sess.Cwd]; done {
				continue
			}
			info := s.o.Resolve(sess.Cwd)
			if info == (project.Info{}) {
				continue
			}
			if b.Projects == nil {
				b.Projects = map[string]store.ProjectInfo{}
			}
			b.Projects[sess.Cwd] = store.ProjectInfo{Root: info.Root, Name: info.Name, Kind: info.Kind}
		}
	}
	return b, res, nil
}

// fail records err on the file's row and keeps the previous committed
// offset, so the next change resumes where the last good read stopped. The
// observed size and mtime are saved too, so broken logs are retried when they
// change. Mutable snapshots are retried on the next pass.
func (s *Service) fail(ctx context.Context, j job, prev store.FileState, err error) {
	if ctx.Err() != nil {
		return // cancelled, not broken
	}
	s.log.Warn("ingest: file failed", "path", j.path, "agent", j.ad.Name(), "err", err)
	st := prev
	st.Size = j.size
	st.MtimeMS = j.mtime
	st.Stamp = j.stamp
	st.LastError = err.Error()
	st.MissingSince = 0
	if err := s.write(ctx, func(ctx context.Context) error { return s.o.Store.Apply(ctx, store.Batch{File: st}) }); err != nil {
		s.log.Error("ingest: record file error", "path", j.path, "err", err)
	}
	s.fileFailed(j.path)
}

// write runs one store write. Writes are serialized, and they ignore
// cancellation so a batch that was parsed is committed before shutdown.
func (s *Service) write(ctx context.Context, f func(context.Context) error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return f(context.WithoutCancel(ctx))
}

func hasRecords(b store.Batch) bool {
	return len(b.Sessions)+len(b.Requests)+len(b.Turns)+len(b.ToolCalls)+
		len(b.Events)+len(b.Reported)+len(b.RateLimits) > 0
}

// walk is filepath.WalkDir that also follows a root which is a symlink, since
// users do link ~/.claude or ~/.codex elsewhere. Links below the root are not
// followed. A missing root is not an error.
func walk(root string, fn fs.WalkDirFunc) {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return
	}
	if fn(root, fs.FileInfoToDirEntry(info), nil) != nil {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		_ = filepath.WalkDir(filepath.Join(root, e.Name()), fn)
	}
}
