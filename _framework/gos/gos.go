package gos

import (
	"gos-build/gos/execute"
	"gos-build/gos/flow"
	"gos-build/gos/terminal"
	"os"
)

var (
	Flow     = flow.NewFlow()
	Terminal = terminal.NewTerminal()
	Exec     = execute.NewExecute()
)

func GetArgs(argIndex int) string {
	argIndex++

	if len(os.Args) > argIndex {
		return os.Args[argIndex]
	}

	return ""
}
