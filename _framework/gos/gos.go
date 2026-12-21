package gos

import (
	"os"
	"runtime"
	"sync"

	"gos-build/gos/count"
	"gos-build/gos/execute"
	"gos-build/gos/exit"
	"gos-build/gos/file"
	"gos-build/gos/flow"
	"gos-build/gos/helpers"
	"gos-build/gos/jsondata"
	"gos-build/gos/lock"
	"gos-build/gos/stop"
	"gos-build/gos/terminal"
)

var (
	Flow     = flow.NewFlow()
	Terminal = terminal.NewTerminal()
	Exec     = execute.NewExecute()
	File     = file.NewFile()
	JSON     = jsondata.NewJSON()
	Helpers  = helpers.Helpers{}
)

// GetArgs returns an argument of the script, counted from 1, or "" when it
// wasn't given. 0 is the script's name.
func GetArgs(argIndex int) string {
	if argIndex >= 0 && argIndex < len(os.Args) {
		return os.Args[argIndex]
	}

	return ""
}

// ErrTimeout is the error of a command or a block that took too long.
var ErrTimeout = stop.ErrTimeout

// Exit ends the script with this exit code. Unlike os.Exit it first removes the
// folders of gos.File.Temp, and kills the commands started with
// gos.Exec.Group.
func Exit(exitCode int) {
	exit.With(exitCode)
}

// OnInterrupt runs fn when the script is asked to stop: with Ctrl-C, by
// SIGTERM, or because its terminal closes. The script then cleans up like Exit
// and ends. Asked a second time, it doesn't wait for fn.
func OnInterrupt(fn func()) {
	exit.OnInterrupt(fn)
}

// Lock is a file that only one program at a time can hold. See FileLock.
func Lock(path string) *lock.FileLock {
	return lock.New(path)
}

// CountBy counts the items that share a name, the biggest count first. Use
// .Top(5) for the first five; each has a .Name and a .Count.
func CountBy[I any, T comparable](items []I, name func(item I) T) count.List[T] {
	return count.By(items, name)
}

// ForEach runs fn for every item, several at the same time, and waits for all
// of them. It runs one per processor at once, and at least 8.
func ForEach[T any](items []T, fn func(item T)) {
	ForEachN(max(8, runtime.NumCPU()), items, fn)
}

// ForEachN is ForEach, but runs at most n at the same time.
func ForEachN[T any](n int, items []T, fn func(item T)) {
	var running sync.WaitGroup
	free := make(chan struct{}, max(1, n))
	for _, item := range items {
		free <- struct{}{}
		running.Add(1)
		go func() {
			defer running.Done()
			defer func() { <-free }()
			fn(item)
		}()
	}
	running.Wait()
}
