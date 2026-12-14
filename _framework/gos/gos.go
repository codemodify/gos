package gos

import (
	"os"
	"runtime"
	"sync"

	"gos-build/gos/count"
	"gos-build/gos/execute"
	"gos-build/gos/file"
	"gos-build/gos/flow"
	"gos-build/gos/helpers"
	"gos-build/gos/jsondata"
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

// CountBy counts the items that share a name, the biggest count first. Use
// .Top(5) for the first five; each has a .Name and a .Count.
func CountBy[I any, T comparable](items []I, name func(item I) T) count.List[T] {
	return count.By(items, name)
}

// ForEach runs fn for every item, several at the same time, and waits for all
// of them. It runs one per processor at once, and at least 8.
func ForEach[T any](items []T, fn func(item T)) {
	var running sync.WaitGroup
	free := make(chan struct{}, max(8, runtime.NumCPU()))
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
