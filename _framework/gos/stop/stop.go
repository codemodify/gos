package stop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gos-build/gos/exit"
)

// ErrTimeout is the error of what took longer than it was allowed to.
var ErrTimeout = errors.New("timed out")

type blockKey struct{}

// Block returns a context for a block that ends early when it is done: see
// EndBlock.
func Block(ctx context.Context) context.Context {
	return context.WithValue(ctx, blockKey{}, true)
}

// EndBlock ends the goroutine, not the script, when ctx is the context of a
// block whose time is up. The block's defers still run.
func EndBlock(ctx context.Context) {
	if ctx != nil && ctx.Err() != nil && ctx.Value(blockKey{}) != nil {
		runtime.Goexit()
	}
}

// Script ends the script with an error message that names the script's line.
func Script(exitCode int, message string) {
	exit.WaitForInterrupt()
	fmt.Fprintf(os.Stderr, "%s%s\n", scriptLine(), strings.TrimRight(message, "\r\n"))
	exit.With(exitCode)
}

// IfErr ends the script when err isn't nil.
func IfErr(err error) {
	if err != nil {
		Script(1, err.Error())
	}
}

func scriptLine() string {
	callers := make([]uintptr, 64)
	frames := runtime.CallersFrames(callers[:runtime.Callers(2, callers)])
	for {
		frame, more := frames.Next()
		// the second name is the script's while its tests run
		if strings.HasPrefix(frame.Function, "main.") || strings.HasPrefix(frame.Function, "gos-build/script.") {
			return fmt.Sprintf("%s:%d: ", filepath.FromSlash(frame.File), frame.Line)
		}
		if !more {
			return ""
		}
	}
}
