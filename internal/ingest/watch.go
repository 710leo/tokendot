package ingest

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/710leo/tokendot/internal/model"
	"github.com/fsnotify/fsnotify"
)

// openWatcher creates the watcher and watches every root, or returns nil
// when watching is impossible and the periodic scan has to do.
func (s *Service) openWatcher() *fsnotify.Watcher {
	w, err := s.newWatcher()
	if err != nil {
		s.log.Warn("ingest: file watcher unavailable, relying on the periodic scan", "every", s.o.RescanEvery, "err", err)
		return nil
	}
	s.watchRoots(w)
	return w
}

// watch keeps syncing until ctx is done. Everything runs on this one
// goroutine, so a debounced file and a periodic pass never overlap. w may be
// nil.
func (s *Service) watch(ctx context.Context, w *fsnotify.Watcher) {
	var (
		events <-chan fsnotify.Event
		errs   <-chan error
	)
	if w != nil {
		events, errs = w.Events, w.Errors
	}

	rescan := time.NewTicker(s.o.RescanEvery)
	defer rescan.Stop()
	limits := time.NewTicker(s.o.LimitPoll)
	defer limits.Stop()
	s.pollLimits(ctx)
	debounce := time.NewTimer(time.Hour)
	debounce.Stop()
	defer debounce.Stop()

	// pending maps a changed file to when it has been quiet long enough.
	pending := map[string]time.Time{}
	schedule := func(path string) {
		if main := s.watchPath(path); main != "" {
			pending[main] = time.Now().Add(s.o.Debounce)
		}
	}
	rearm := func() {
		if len(pending) == 0 {
			return
		}
		next := time.Time{}
		for _, at := range pending {
			if next.IsZero() || at.Before(next) {
				next = at
			}
		}
		debounce.Reset(time.Until(next))
	}

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if ev.Has(fsnotify.Create) {
				if info, err := os.Lstat(ev.Name); err == nil && info.IsDir() {
					// Files may land in a new directory before its watch
					// exists, so pick up whatever is already there.
					s.addTree(w, s.adapterForDir(ev.Name), ev.Name, schedule)
					rearm()
					continue
				}
			}
			schedule(ev.Name)
			rearm()
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			s.log.Warn("ingest: file watcher", "err", err)
		case <-debounce.C:
			now := time.Now()
			for path, at := range pending {
				if ctx.Err() != nil {
					return
				}
				if !at.After(now) {
					delete(pending, path)
					s.syncPath(ctx, path)
				}
			}
			rearm()
		case <-limits.C:
			s.pollLimits(ctx)
		case <-rescan.C:
			if w != nil {
				s.watchRoots(w)
			}
			if err := s.pass(ctx, false); err != nil && ctx.Err() == nil {
				s.log.Error("ingest: periodic scan", "err", err)
			}
		}
	}
}

// watchRoots adds watches for roots that are not watched yet: at start, and
// later for roots that did not exist then or were removed and recreated.
func (s *Service) watchRoots(w *fsnotify.Watcher) {
	watched := w.WatchList()
	for _, ad := range s.o.Adapters {
		for _, root := range ad.Roots() {
			if !slices.Contains(watched, root) {
				s.addTree(w, ad, root, nil)
			}
		}
	}
}

func (s *Service) adapterForDir(dir string) model.Adapter {
	for _, ad := range s.o.Adapters {
		for _, root := range ad.Roots() {
			if rel, err := filepath.Rel(root, dir); err == nil && !strings.HasPrefix(rel, "..") {
				return ad
			}
		}
	}
	return nil
}

// addTree watches root and every directory below it, and hands each regular
// file to onFile when it is not nil. Directories that vanish meanwhile are
// ignored.
func (s *Service) addTree(w *fsnotify.Watcher, ad model.Adapter, root string, onFile func(path string)) {
	skipper, _ := ad.(dirSkipper)
	if skipper != nil && skipper.SkipDir(root) {
		return
	}
	var failed int
	var firstErr error
	walk(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && skipper != nil && skipper.SkipDir(path) {
				return filepath.SkipDir
			}
			if err := w.Add(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				failed++
				if firstErr == nil {
					firstErr = err
				}
			}
			return nil
		}
		if onFile != nil && d.Type().IsRegular() {
			onFile(path)
		}
		return nil
	})
	if failed > 0 {
		// Usually the descriptor limit on kqueue systems; the periodic scan
		// still covers these directories.
		s.log.Warn("ingest: cannot watch directories", "root", root, "count", failed, "err", firstErr)
	}
}
