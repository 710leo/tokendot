package api

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

// Done is called when the follower enters the select on the shared read.
type quotaWaitContext struct {
	context.Context
	waiting chan struct{}
}

func (c quotaWaitContext) Done() <-chan struct{} {
	close(c.waiting)
	return c.Context.Done()
}

func TestAgyRefreshSharesPendingRead(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	failed := errors.New("agy quota temporarily unavailable")
	s := server{Deps: Deps{RefreshAgyLimits: func(context.Context) error {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return failed
		}
		return nil
	}}}
	first := make(chan error, 1)
	go func() { first <- s.readAgyLimits(t.Context()) }()
	<-started

	waiting := make(chan struct{})
	second := make(chan error, 1)
	go func() { second <- s.readAgyLimits(quotaWaitContext{Context: t.Context(), waiting: waiting}) }()
	select {
	case <-waiting:
	case err := <-second:
		t.Fatalf("overlapping refresh returned before the shared read: %v", err)
	}
	close(release)
	if a, b := <-first, <-second; a != failed || b != failed || calls.Load() != 1 {
		t.Fatalf("overlapping calls: leader %v, follower %v, CLI calls %d", a, b, calls.Load())
	}
	if err := s.readAgyLimits(t.Context()); err != nil || calls.Load() != 2 {
		t.Fatalf("next opening did not start a new read: err %v, CLI calls %d", err, calls.Load())
	}
}

func TestKimiRefreshSharesPendingRead(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	s := server{Deps: Deps{RefreshKimiLimits: func(context.Context) error {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return nil
	}}}
	first := make(chan error, 1)
	go func() { first <- s.readKimiLimits(t.Context()) }()
	<-started

	waiting := make(chan struct{})
	second := make(chan error, 1)
	go func() { second <- s.readKimiLimits(quotaWaitContext{Context: t.Context(), waiting: waiting}) }()
	select {
	case <-waiting:
	case err := <-second:
		t.Fatalf("overlapping refresh returned before the shared read: %v", err)
	}
	close(release)
	if a, b := <-first, <-second; a != nil || b != nil || calls.Load() != 1 {
		t.Fatalf("overlapping calls: leader %v, follower %v, calls %d", a, b, calls.Load())
	}
}
