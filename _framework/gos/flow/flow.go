package flow

import "sync"

// Flow runs blocks one after another or at the same time.
type Flow interface {
	// Run runs fn and waits for it.
	Run(fn func()) Flow
	// RunParallel starts fn and goes on.
	RunParallel(fn func()) Flow
	// OnDone waits for the parallel blocks of its own chain, then runs fn.
	OnDone(fn func())
}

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

type chain struct {
	wg sync.WaitGroup
}

func (thisRef *chain) Run(fn func()) Flow {
	fn()
	return thisRef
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
