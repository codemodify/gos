package execute

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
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
	steps []step
}

func (thisRef *pipeline) Pipe(cmdWithArgs string, args ...string) Pipeline {
	// a copy: two pipelines may start from the same one
	steps := append([]step{}, thisRef.steps...)
	return &pipeline{append(steps, step{cmdWithArgs, args})}
}

func (thisRef *pipeline) Run() string {
	result := thisRef.RunCatchErr()
	stopIfFailed(thisRef.describe(), result)
	return result.Output
}

func (thisRef *pipeline) RunIgnoreErr() string {
	return thisRef.RunCatchErr().Output
}

func (thisRef *pipeline) RunCatchErr() Result {
	var output bytes.Buffer
	result, messages := thisRef.run(&output)
	result.Output = output.String() + messages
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
	stopIfFailed(thisRef.describe(), result)
}

// run starts every command, waits for them, and returns the first failure and
// what the commands wrote to stderr.
func (thisRef *pipeline) run(output io.Writer) (Result, string) {
	count := len(thisRef.steps)
	commands := make([]*exec.Cmd, count)
	messages := make([]bytes.Buffer, count)
	for i, step := range thisRef.steps {
		cmd, err := newCommand(step.cmdWithArgs, step.args)
		if err != nil {
			return Result{ExitCode: -1, Err: err}, ""
		}
		cmd.Stderr = &messages[i]
		commands[i] = cmd
	}

	var pipes []*os.File
	closePipes := func() {
		for _, pipe := range pipes {
			pipe.Close()
		}
	}
	for i := 0; i+1 < count; i++ {
		reader, writer, err := os.Pipe()
		if err != nil {
			closePipes()
			return Result{ExitCode: -1, Err: err}, ""
		}
		pipes = append(pipes, reader, writer)
		commands[i].Stdout = writer
		commands[i+1].Stdin = reader
	}
	commands[count-1].Stdout = output

	result := Result{}
	fail := func(i int, code int, err error) {
		if result.Err == nil {
			result = Result{ExitCode: code, Err: fmt.Errorf("%s: %w", commands[i].Args[0], err)}
		}
	}

	started := 0
	for i, cmd := range commands {
		if err := cmd.Start(); err != nil {
			fail(i, -1, err)
			break
		}
		started++
	}
	closePipes() // the commands have their own copies

	var all strings.Builder
	for i, cmd := range commands[:started] {
		err := cmd.Wait()
		// like head, a command may stop reading early: that's not a failure
		stoppedEarly := i+1 < started && err != nil && strings.Contains(err.Error(), "broken pipe")
		if err != nil && !stoppedEarly {
			fail(i, exitCode(cmd), err)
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
