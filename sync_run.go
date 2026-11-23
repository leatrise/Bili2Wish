package main

import (
	"context"
	"errors"
	"sync"
	"time"
)

var errSyncPaused = errors.New("sync paused")

// A run keeps its progress across active periods and counts only active time.
type syncRun struct {
	mu        sync.Mutex
	parent    context.Context
	ctx       context.Context
	cancel    context.CancelCauseFunc
	stopTimer context.CancelFunc
	remaining time.Duration
	resumed   chan struct{}
}

func newSyncRun(parent context.Context, timeout time.Duration) *syncRun {
	run := &syncRun{parent: parent, remaining: timeout}
	run.startPeriod()
	return run
}

func (r *syncRun) startPeriod() {
	period, stop := context.WithTimeout(r.parent, r.remaining)
	r.ctx, r.cancel = context.WithCancelCause(period)
	r.stopTimer = stop
}

func (r *syncRun) setPaused(paused bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if paused {
		deadline, _ := r.ctx.Deadline()
		r.remaining = time.Until(deadline)
		r.resumed = make(chan struct{})
		r.cancel(errSyncPaused)
		r.stopTimer()
		return
	}
	r.startPeriod()
	close(r.resumed)
	r.resumed = nil
}

func (r *syncRun) close() {
	r.cancel(context.Canceled)
	r.stopTimer()
}

func (r *syncRun) step(work func(context.Context) error) error {
	for {
		r.mu.Lock()
		ctx, resumed := r.ctx, r.resumed
		r.mu.Unlock()
		if resumed != nil {
			select {
			case <-resumed:
				continue
			case <-r.parent.Done():
				return r.parent.Err()
			}
		}
		err := ctx.Err()
		if err == nil {
			err = work(ctx)
		}
		if err != nil && errors.Is(context.Cause(ctx), errSyncPaused) {
			continue
		}
		return err
	}
}
