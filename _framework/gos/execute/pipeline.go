package execute

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
)

// Pipeline is a chain of commands. It fails when any of them fails.
type Pipeline interface {
	// Pipe adds a command that reads the output of the one before it.
	Pipe(cmdWithArgs string, args ...string) Pipeline
	// Run returns the last command's output. It stops the script on a failure.
	Run() string
	// RunIgnoreErr returns the output, and goes on after a failure.
	RunIgnoreErr() string
	// RunCatchErr lets the script handle a failure.
	RunCatchErr() Result
	// ToFile writes the output to a file, replacing what it held. It stops the
	// script on a failure.
	ToFile(path string)
	// AppendToFile adds the output at the end of a file. It stops the script
	// on a failure.
	AppendToFile(path string)
}

type step struct {
	cmdWithArgs string
	args        []string
}

type pipeline struct {
	how   execute
	steps []step
}

func (thisRef *pipeline) Pipe(cmdWithArgs string, args ...string) Pipeline {
	// a copy: two pipelines may start from the same one
	steps := append([]step{}, thisRef.steps...)
	return &pipeline{thisRef.how, append(steps, step{cmdWithArgs, args})}
}

func (thisRef *pipeline) Run() string {
	result := thisRef.RunCatchErr()
	thisRef.how.stopIfFailed(thisRef.describe(), result)
	return result.Output
}

func (thisRef *pipeline) RunIgnoreErr() string {
	return thisRef.RunCatchErr().Output
}

func (thisRef *pipeline) RunCatchErr() Result {
	var output bytes.Buffer
	result, messages := thisRef.run(&output)
	result.Output, result.Stdout, result.Stderr = trimEnd(output.String()+messages), trimEnd(output.String()), trimEnd(messages)
	return result
}

func (thisRef *pipeline) ToFile(path string) {
	thisRef.writeTo(path, os.O_TRUNC)
}

func (thisRef *pipeline) AppendToFile(path string) {
	thisRef.writeTo(path, os.O_APPEND)
}

func (thisRef *pipeline) writeTo(path string, mode int) {
	result := Result{ExitCode: -1}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|mode, 0644)
	if err == nil {
		result, result.Output = thisRef.run(file)
		err = file.Close()
	}
	if result.Err == nil {
		result.Err = err
	}
	thisRef.how.stopIfFailed(thisRef.describe(), result)
}

// run starts every command, waits for them, and returns the first failure and
// what the commands wrote to stderr. Stdin and Files are for the first command,
// the time limit is for all of them together.
func (thisRef *pipeline) run(output io.Writer) (Result, string) {
	how := thisRef.how
	log, err := how.openLog()
	if err != nil {
		return Result{ExitCode: -1, Err: err}, ""
	}
	defer log.Close()
	if how.limit > 0 {
		parent := how.ctx
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithTimeoutCause(parent, how.limit, timeoutError(how.limit))
		defer cancel()
		how.ctx, how.limit = ctx, 0
	}

	count := len(thisRef.steps)
	commands := make([]*command, count)
	messages := make([]bytes.Buffer, count)
	// no command runs yet when this returns early
	closeAll := func() {
		for _, command := range commands {
			if command != nil {
				command.closePipes()
				command.cancel()
			}
		}
	}
	for i, step := range thisRef.steps {
		if i == 1 {
			how.stdin, how.files = nil, nil
		}
		command, err := how.newCommand(step.cmdWithArgs, step.args)
		if err != nil {
			closeAll()
			return Result{ExitCode: -1, Err: err}, ""
		}
		commands[i] = command
		defer command.cancel()
	}
	for i, command := range commands {
		if err := command.writeStderrTo(log.with(&messages[i])); err != nil {
			closeAll()
			return Result{ExitCode: -1, Err: err}, ""
		}
		if i+1 == count {
			err = command.writeStdoutTo(log.with(output))
		} else {
			err = command.pipeTo(commands[i+1])
		}
		if err != nil {
			closeAll()
			return Result{ExitCode: -1, Err: err}, ""
		}
	}

	result := Result{}
	fail := func(i int, code int, err error) {
		if result.Err == nil {
			result = Result{ExitCode: code, Err: fmt.Errorf("%s: %w", commands[i].cmd.Args[0], err)}
		}
	}

	started := 0
	for i, command := range commands {
		if err := command.start(); err != nil {
			fail(i, -1, err)
			break
		}
		started++
	}
	for _, command := range commands[started:] {
		command.closePipes()
	}

	var all strings.Builder
	for i, command := range commands[:started] {
		ended := command.waitForOutput()
		// like head, a command may stop reading early: that's not a failure
		stoppedEarly := i+1 < started && ended.Err != nil && strings.Contains(ended.Err.Error(), "broken pipe")
		if ended.Err != nil && !stoppedEarly {
			fail(i, ended.ExitCode, ended.Err)
		}
		all.Write(messages[i].Bytes())
	}
	return result, all.String()
}

func (thisRef *pipeline) describe() string {
	var commands []string
	for _, step := range thisRef.steps {
		commands = append(commands, describe(step.cmdWithArgs, step.args))
	}
	return strings.Join(commands, " | ")
}
