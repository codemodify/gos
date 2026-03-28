package flow

import "sync"

type Flow interface {
	Run(fn func()) Flow
	RunParallel(fn func()) Flow
	OnDone(fn func())
}

type flow struct {
	wg *sync.WaitGroup
}

func NewFlow() Flow {
	return &flow{
		wg: &sync.WaitGroup{},
	}
}

func (thisRef *flow) Run(fn func()) Flow {
	fn()
	return thisRef
}

func (thisRef *flow) RunParallel(fn func()) Flow {
	thisRef.wg.Add(1)
	go func() {
		fn()
		thisRef.wg.Done()
	}()
	return thisRef
}

func (thisRef *flow) OnDone(fn func()) {
	thisRef.wg.Wait()
	fn()
}
