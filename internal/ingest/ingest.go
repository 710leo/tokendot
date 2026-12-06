package ingest

import (
	"context"
	"log/slog"
	"runtime"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/pricing"
	"github.com/710leo/tokendot/internal/project"
	"github.com/710leo/tokendot/internal/store"
)

// Options configures a Service.
type Options struct {
	Adapters        []model.Adapter
	Store           store.API
	Prices          *pricing.Table                // nil means leave costs nil
	Resolve         func(cwd string) project.Info // nil means no projects; must be safe for concurrent use
	LimitFile       *LimitFile                    // nil means no limit file to poll
	ExtraLimitFiles []*LimitFile                  // optional additional local limit snapshot files
	LimitPoll       time.Duration                 // how often limit files are checked; default 5s
	Debounce        time.Duration                 // default 2s
	RescanEvery     time.Duration                 // default 60s
	Workers         int                           // parallel parsers during backfill; default min(4, NumCPU)
	Logger          *slog.Logger                  // default slog.Default()
}

const (
	// progressEvery limits EventProgress during the backfill.
	progressEvery = 250 * time.Millisecond
	// changedEvery limits EventChanged: a burst of applies yields one event.
	changedEvery = time.Second
	// subBuffer is the channel size of each subscriber.
	subBuffer = 16
)

// Service keeps the store in sync with the agents' session files.
type Service struct {
	o   Options
	log *slog.Logger

	// newWatcher is a seam for tests that need the watcher to fail.
	newWatcher func() (*fsnotify.Watcher, error)

	// passMu keeps passes and single-file syncs from overlapping, so a file is
	// never parsed twice at once and its offset can only move forward.
	passMu sync.Mutex
	// writeMu serializes every store write.
	writeMu sync.Mutex

	mu           sync.Mutex
	progress     Progress
	errFiles     map[string]bool // files whose last attempt failed
	lastProgress time.Time       // when EventProgress was last sent
	lastChanged  time.Time       // when EventChanged was last sent
	changedTimer *time.Timer     // pending trailing EventChanged, if any
	timers       sync.WaitGroup  // running changedTimer callbacks
	subs         map[int]chan Event
	nextSub      int

	// limitMu guards the limit file state: the version last stored and the
	// version whose failure was last logged, per configured LimitFile.
	limitMu     sync.Mutex
	limitSeen   map[*LimitFile]limitStamp
	limitFailed map[*LimitFile]limitStamp
}

// New returns a Service. It does nothing until SyncOnce or Run is called.
func New(o Options) *Service {
	if o.Debounce <= 0 {
		o.Debounce = 2 * time.Second
	}
	if o.RescanEvery <= 0 {
		o.RescanEvery = 60 * time.Second
	}
	if o.LimitPoll <= 0 {
		o.LimitPoll = 5 * time.Second
	}
	if o.Workers <= 0 {
		o.Workers = min(4, runtime.NumCPU())
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Service{
		o:           o,
		log:         o.Logger,
		newWatcher:  fsnotify.NewWatcher,
		progress:    Progress{State: StateIdle},
		errFiles:    map[string]bool{},
		subs:        map[int]chan Event{},
		limitSeen:   map[*LimitFile]limitStamp{},
		limitFailed: map[*LimitFile]limitStamp{},
	}
}

// Progress returns the current state of the ingest loop.
func (s *Service) Progress() Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.progressLocked()
}

func (s *Service) progressLocked() Progress {
	p := s.progress
	p.FileErrors = len(s.errFiles)
	return p
}

// Subscribe returns a channel of events and a function that ends the
// subscription and closes the channel. Events are dropped for a subscriber
// whose channel is full, so a slow reader never holds up ingest.
func (s *Service) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, subBuffer)
	s.mu.Lock()
	id := s.nextSub
	s.nextSub++
	s.subs[id] = ch
	s.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			// Closing under mu means publishLocked can never send on it.
			s.mu.Lock()
			delete(s.subs, id)
			close(ch)
			s.mu.Unlock()
		})
	}
}

func (s *Service) publishLocked(kind string) {
	ev := Event{Kind: kind, Progress: s.progressLocked()}
	for _, ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// startBackfill switches to the backfill state. setTotal follows once
// discovery knows how many files need parsing.
func (s *Service) startBackfill() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.progress.State = StateBackfill
	s.progress.FilesTotal = 0
	s.progress.FilesDone = 0
	s.lastProgress = time.Now()
	s.publishLocked(EventProgress)
}

func (s *Service) setTotal(total int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.progress.FilesTotal = total
	s.lastProgress = time.Now()
	s.publishLocked(EventProgress)
}

func (s *Service) fileDone() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.progress.FilesDone++
	if now := time.Now(); now.Sub(s.lastProgress) >= progressEvery {
		s.lastProgress = now
		s.publishLocked(EventProgress)
	}
}

func (s *Service) endBackfill() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.progress.State = StateIdle
	s.lastProgress = time.Now()
	s.publishLocked(EventProgress)
}

// setErrors replaces the set of failed files, seeded from the store.
func (s *Service) setErrors(paths map[string]bool) {
	s.mu.Lock()
	s.errFiles = paths
	s.mu.Unlock()
}

func (s *Service) fileFailed(path string) {
	s.mu.Lock()
	s.errFiles[path] = true
	s.mu.Unlock()
}

func (s *Service) fileGone(path string) {
	s.mu.Lock()
	delete(s.errFiles, path)
	s.mu.Unlock()
}

// fileStored records a successful apply. stored says whether the batch
// carried records, which is what the UI cares about.
func (s *Service) fileStored(path string, stored bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.errFiles, path)
	if !stored {
		return
	}
	s.progress.LastSyncAt = time.Now().UnixMilli()
	s.noteChangedLocked()
}

// noteChangedLocked sends EventChanged now if none went out in the last
// changedEvery, otherwise makes sure one goes out when that window ends, so
// the last change of a burst is never lost.
func (s *Service) noteChangedLocked() {
	if s.changedTimer != nil {
		return
	}
	wait := changedEvery - time.Since(s.lastChanged)
	if wait <= 0 {
		s.lastChanged = time.Now()
		s.publishLocked(EventChanged)
		return
	}
	s.timers.Add(1)
	s.changedTimer = time.AfterFunc(wait, func() {
		defer s.timers.Done()
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.changedTimer == nil {
			return // flushed by flushChanged
		}
		s.changedTimer = nil
		s.lastChanged = time.Now()
		s.publishLocked(EventChanged)
	})
}

// flushChanged sends a pending EventChanged right away and waits for any
// timer callback, so no goroutine is left behind when Run returns.
func (s *Service) flushChanged() {
	s.mu.Lock()
	if t := s.changedTimer; t != nil {
		s.changedTimer = nil
		if t.Stop() {
			s.timers.Done() // the callback will never run
		}
		s.lastChanged = time.Now()
		s.publishLocked(EventChanged)
	}
	s.mu.Unlock()
	s.timers.Wait()
}

// Run does a first SyncOnce (the backfill), then watches the roots and keeps
// syncing changed files until ctx is done. It returns nil on cancellation,
// after in-flight work has finished.
func (s *Service) Run(ctx context.Context) error {
	defer s.flushChanged()
	if err := s.pass(ctx, true); err != nil && ctx.Err() == nil {
		// The store may come back; the periodic pass will retry.
		s.log.Error("ingest: backfill failed", "err", err)
	}
	s.endBackfill()
	if ctx.Err() != nil {
		return nil
	}
	// Watches go up only after the backfill: kqueue holds a descriptor per
	// watched file, and running out of them while the backfill opens files
	// would record errors on files that may never change again. Writes made
	// during the backfill are caught by the next write or the periodic pass.
	w := s.openWatcher()
	if w != nil {
		defer w.Close()
	}
	s.watch(ctx, w)
	return nil
}
