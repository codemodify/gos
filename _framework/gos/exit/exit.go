// Package exit ends the script, and cleans up before it does.
package exit

import (
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	mutex       sync.Mutex
	cleanups    = map[int]func(){}
	lastCleanup int
	onInterrupt []func()
	interrupted bool

	once    sync.Once // the first to end the script does it, the others wait
	watched sync.Once
)

// Before runs cleanup before the script ends, however it ends. The function it
// returns takes that back.
func Before(cleanup func()) (forget func()) {
	watch()
	mutex.Lock()
	defer mutex.Unlock()
	lastCleanup++
	id := lastCleanup
	cleanups[id] = cleanup
	return func() {
		mutex.Lock()
		defer mutex.Unlock()
		delete(cleanups, id)
	}
}

// OnInterrupt runs fn when the script is asked to stop, before the cleanup.
func OnInterrupt(fn func()) {
	mutex.Lock()
	onInterrupt = append(onInterrupt, fn)
	mutex.Unlock()
	watch()
}

// With ends the script.
func With(exitCode int) {
	WaitForInterrupt()
	once.Do(func() {
		cleanUp()
		os.Exit(exitCode)
	})
}

// Finish cleans up at the end of the script's main.
func Finish() {
	WaitForInterrupt()
	once.Do(cleanUp)
}

// WaitForInterrupt never returns once the script was asked to stop: the
// interrupt ends it. The functions of OnInterrupt themselves go on.
func WaitForInterrupt() {
	mutex.Lock()
	expected := len(onInterrupt) > 0
	mutex.Unlock()
	if expected && !handlesInterrupt() {
		// Ctrl-C also reaches the commands: one may end, and seem to fail,
		// just before the script hears about it
		time.Sleep(100 * time.Millisecond)
	}
	mutex.Lock()
	stopping := interrupted
	mutex.Unlock()
	if stopping && !handlesInterrupt() {
		select {}
	}
}

func cleanUp() {
	mutex.Lock()
	var all []func()
	for id := lastCleanup; id > 0; id-- { // the last one first
		if cleanup, ok := cleanups[id]; ok {
			all = append(all, cleanup)
		}
	}
	clear(cleanups)
	mutex.Unlock()
	for _, cleanup := range all {
		cleanup()
	}
}

// watch starts to listen for interrupts. One that the script's starter ignores,
// as nohup does, stays ignored.
func watch() {
	watched.Do(func() {
		signals := make(chan os.Signal, 2)
		for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
			if !signal.Ignored(sig) {
				signal.Notify(signals, sig)
			}
		}
		go func() {
			sig := <-signals
			mutex.Lock()
			interrupted = true
			functions := onInterrupt
			mutex.Unlock()

			done := make(chan struct{})
			go func() {
				defer close(done)
				runInterruptFunctions(functions)
			}()
			select {
			case <-done:
			case <-signals: // asked again: don't wait for the functions
			}
			once.Do(func() {
				cleanUp()
				endBySignal(sig)
			})
		}()
	})
}

func runInterruptFunctions(functions []func()) {
	for i := len(functions) - 1; i >= 0; i-- {
		functions[i]()
	}
}

// handlesInterrupt tells whether it is called from a function of OnInterrupt.
func handlesInterrupt() bool {
	callers := make([]uintptr, 256)
	frames := runtime.CallersFrames(callers[:runtime.Callers(2, callers)])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, "exit.runInterruptFunctions") {
			return true
		}
		if !more {
			return false
		}
	}
}

// signalCode is what a shell reports for a command that a signal ended.
func signalCode(sig os.Signal) int {
	if number, ok := sig.(syscall.Signal); ok {
		return 128 + int(number)
	}
	return 1
}
