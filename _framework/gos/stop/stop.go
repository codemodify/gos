package stop

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Script ends the script with an error message that names the script's line.
func Script(exitCode int, message string) {
	fmt.Fprintf(os.Stderr, "%s%s\n", scriptLine(), strings.TrimRight(message, "\r\n"))
	os.Exit(exitCode)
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
		if strings.HasPrefix(frame.Function, "main.") {
			return fmt.Sprintf("%s:%d: ", filepath.FromSlash(frame.File), frame.Line)
		}
		if !more {
			return ""
		}
	}
}
