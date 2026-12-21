package flow

import (
	"context"
	"sync"
	"time"

	"gos-build/gos/stop"
)

// Flow runs blocks one after another or at the same time.
type Flow interface {
	// Run runs fn and waits for it.
	Run(fn func()) Flow
	// RunParallel starts fn and goes on.
	RunParallel(fn func()) Flow
	// OnDone waits for the parallel blocks of its own chain, then runs fn.
	OnDone(fn func())
	// Timeout runs fn and waits for it, but no longer than limit: it returns
	// gos.ErrTimeout then, and nil otherwise. Commands that fn starts with
	// gos.Exec.Context(ctx) are killed when the time is up, and end the block.
	Timeout(limit time.Duration, fn func(ctx context.Context)) error
}

// timeToEnd is how long a block has to end once its time is up.
const timeToEnd = 5 * time.Second

// NewFlow returns the start of every chain. Each call on it begins a new
// chain, so separate and nested chains never wait for each other.
func NewFlow() Flow {
	return start{}
}

// running counts the parallel blocks of all chains.
var running sync.WaitGroup

// WaitAll waits for every parallel block, also those without an OnDone.
func WaitAll() {
	running.Wait()
}

type start struct{}

func (start) Run(fn func()) Flow         { return (&chain{}).Run(fn) }
func (start) RunParallel(fn func()) Flow { return (&chain{}).RunParallel(fn) }
func (start) OnDone(fn func())           { fn() }

func (start) Timeout(limit time.Duration, fn func(ctx context.Context)) error {
	ctx, cancel := context.WithTimeout(stop.Block(context.Background()), limit)
	defer cancel()

	ended := make(chan struct{})
	finished := false
	go func() {
		defer close(ended)
		fn(ctx)
		finished = true
	}()

	select {
	case <-ended:
	case <-ctx.Done():
		select {
		case <-ended:
		case <-time.After(timeToEnd): // Go can't stop a block that goes on
		}
		return stop.ErrTimeout
	}
	if !finished && ctx.Err() != nil {
		return stop.ErrTimeout
	}
	return nil
}

type chain struct {
	wg sync.WaitGroup
}

func (thisRef *chain) Run(fn func()) Flow {
	fn()
	return thisRef
}

func (thisRef *chain) Timeout(limit time.Duration, fn func(ctx context.Context)) error {
	return start{}.Timeout(limit, fn)
}

func (thisRef *chain) RunParallel(fn func()) Flow {
	running.Add(1)
	thisRef.wg.Add(1)
	go func() {
		defer running.Done()
		defer thisRef.wg.Done()
		fn()
	}()
	return thisRef
}

func (thisRef *chain) OnDone(fn func()) {
	thisRef.wg.Wait()
	fn()
}
