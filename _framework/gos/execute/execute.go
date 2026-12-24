package execute

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"gos-build/gos/stop"
)

// Result is how a command ended.
type Result struct {
	Output   string // stdout and stderr together
	Stdout   string // only stdout. For a pipeline, the last command's
	Stderr   string // only stderr
	ExitCode int    // -1 when the command didn't start or was killed
	Err      error  // nil when the command succeeded
}

// Execute runs commands, without a shell. cmdWithArgs is split on spaces,
// 'single' and "double" quotes keep spaces, and \" is a quote inside double
// quotes. Each one of args is passed on as it is: use them for values such as
// file names.
//
// In, Env, Clean, Timeout, Stdin, Tee, Group, Files and Context say how to run
// it, in any order: gos.Exec.In("src").Env("A=1").Run("make"). They change
// nothing for other commands, so what they return can be kept and used again,
// also in blocks that run at the same time.
type Execute interface {
	// Run returns the command's output, without the newlines at its end, as
	// $(...) in a shell. It stops the script if it fails.
	Run(cmdWithArgs string, args ...string) string
	// RunIgnoreErr returns the output, and goes on if the command fails.
	RunIgnoreErr(cmdWithArgs string, args ...string) string
	// RunCatchErr lets the script handle a failure. Its texts have no
	// newlines at their end either.
	RunCatchErr(cmdWithArgs string, args ...string) Result
	// Interactive connects the command to the terminal: its output shows as
	// it comes, and it can ask for input. It stops the script if it fails.
	Interactive(cmdWithArgs string, args ...string)
	// Pipe starts a pipeline, where each command reads the output of the one
	// before it.
	Pipe(cmdWithArgs string, args ...string) Pipeline
	// Start starts the command and goes on: the script can talk to it, wait
	// for it or stop it. It stops the script if the command can't start.
	Start(cmdWithArgs string, args ...string) *Process

	// In runs the command in this folder.
	In(folder string) Execute
	// Env adds variables such as "A=1" to the command's environment.
	Env(variables ...string) Execute
	// Clean leaves out the script's own environment, except HOME and PATH.
	Clean() Execute
	// Timeout kills the command when it runs longer. The error is
	// gos.ErrTimeout then.
	Timeout(limit time.Duration) Execute
	// Stdin is what the command reads as its input.
	Stdin(text string) Execute
	// Tee also writes the output to this file as it comes, replacing what the
	// file held.
	Tee(path string) Execute
	// Group ties the command and all it starts to the script: they are killed
	// together, by Timeout, by Process.Kill, when the command itself ends, and
	// when the script ends. Interactive ignores it.
	Group() Execute
	// Files hands open files to the command, as its files 3, 4 and so on. Close
	// your own ones after the command started. Windows doesn't have this.
	Files(files ...*os.File) Execute
	// Context kills the command when ctx is done. Use it with the ctx of
	// gos.Flow.Timeout.
	Context(ctx context.Context) Execute
}

// execute holds how to run a command.
type execute struct {
	folder string
	env    []string
	clean  bool
	limit  time.Duration
	stdin  *string
	tee    string
	group  bool
	files  []*os.File
	ctx    context.Context
}

func NewExecute() Execute {
	return execute{}
}

func (thisRef execute) In(folder string) Execute {
	thisRef.folder = folder
	return thisRef
}

func (thisRef execute) Env(variables ...string) Execute {
	thisRef.env = append(append([]string{}, thisRef.env...), variables...)
	return thisRef
}

func (thisRef execute) Clean() Execute {
	thisRef.clean = true
	return thisRef
}

func (thisRef execute) Timeout(limit time.Duration) Execute {
	thisRef.limit = limit
	return thisRef
}

func (thisRef execute) Stdin(text string) Execute {
	thisRef.stdin = &text
	return thisRef
}

func (thisRef execute) Tee(path string) Execute {
	thisRef.tee = path
	return thisRef
}

func (thisRef execute) Group() Execute {
	thisRef.group = true
	return thisRef
}

func (thisRef execute) Files(files ...*os.File) Execute {
	thisRef.files = files
	return thisRef
}

func (thisRef execute) Context(ctx context.Context) Execute {
	thisRef.ctx = ctx
	return thisRef
}

func (thisRef execute) Run(cmdWithArgs string, args ...string) string {
	var output bytes.Buffer
	result := thisRef.run(&output, nil, cmdWithArgs, args)
	result.Output = trimEnd(output.String())
	thisRef.stopIfFailed(describe(cmdWithArgs, args), result)
	return result.Output
}

func (thisRef execute) RunIgnoreErr(cmdWithArgs string, args ...string) string {
	var output bytes.Buffer
	thisRef.run(&output, nil, cmdWithArgs, args)
	return trimEnd(output.String())
}

func (thisRef execute) RunCatchErr(cmdWithArgs string, args ...string) Result {
	var output, stdout, stderr bytes.Buffer
	both := &lockedWriter{to: &output}
	result := thisRef.run(io.MultiWriter(both, &stdout), io.MultiWriter(both, &stderr), cmdWithArgs, args)
	result.Output, result.Stdout, result.Stderr = trimEnd(output.String()), trimEnd(stdout.String()), trimEnd(stderr.String())
	return result
}

// trimEnd removes the newlines at the end of a command's output, as $(...)
// does in a shell: "\n" and "\r\n".
func trimEnd(text string) string {
	return strings.TrimRight(text, "\r\n")
}

// run runs a command to its end. Without a stderr, both go to stdout, in the
// order the command wrote them.
func (thisRef execute) run(stdout, stderr io.Writer, cmdWithArgs string, args []string) Result {
	log, err := thisRef.openLog()
	if err != nil {
		return Result{ExitCode: -1, Err: err}
	}
	defer log.Close()
	command, err := thisRef.newCommand(cmdWithArgs, args)
	if err != nil {
		return Result{ExitCode: -1, Err: err}
	}
	defer command.cancel()
	if err := command.writeTo(log.with(stdout), log.with(stderr)); err != nil {
		return command.failed(err)
	}
	if err := command.start(); err != nil {
		return command.failed(err)
	}
	return command.waitForOutput()
}

func (thisRef execute) Interactive(cmdWithArgs string, args ...string) {
	thisRef.stopIfFailed(describe(cmdWithArgs, args), thisRef.interactive(cmdWithArgs, args))
}

func (thisRef execute) interactive(cmdWithArgs string, args []string) Result {
	thisRef.group = false // the terminal is not for commands in another group
	log, err := thisRef.openLog()
	if err != nil {
		return Result{ExitCode: -1, Err: err}
	}
	defer log.Close()
	command, err := thisRef.newCommand(cmdWithArgs, args)
	if err != nil {
		return Result{ExitCode: -1, Err: err}
	}
	defer command.cancel()
	if thisRef.stdin == nil {
		command.cmd.Stdin = os.Stdin
	}
	command.cmd.Stdout = os.Stdout
	command.cmd.Stderr = os.Stderr
	if log.file != nil {
		if err := command.writeTo(log.with(os.Stdout), log.with(os.Stderr)); err != nil {
			return command.failed(err)
		}
	}
	if err := command.start(); err != nil {
		return command.failed(err)
	}
	return command.waitForOutput()
}

func (thisRef execute) Pipe(cmdWithArgs string, args ...string) Pipeline {
	return (&pipeline{how: thisRef}).Pipe(cmdWithArgs, args...)
}

// teeLog is the file of Tee, or nothing.
type teeLog struct {
	file *os.File
}

func (thisRef execute) openLog() (teeLog, error) {
	if thisRef.tee == "" {
		return teeLog{}, nil
	}
	file, err := os.Create(thisRef.tee)
	return teeLog{file}, err
}

func (thisRef teeLog) with(writer io.Writer) io.Writer {
	if thisRef.file == nil || writer == nil {
		return writer
	}
	return io.MultiWriter(writer, thisRef.file)
}

func (thisRef teeLog) Close() error {
	if thisRef.file == nil {
		return nil
	}
	return thisRef.file.Close()
}

func describe(cmdWithArgs string, args []string) string {
	return strings.Join(append([]string{cmdWithArgs}, args...), " ")
}

func (thisRef execute) stopIfFailed(command string, result Result) {
	if result.Err == nil {
		return
	}
	stop.EndBlock(thisRef.ctx)
	code := result.ExitCode
	if code <= 0 {
		code = 1
	}
	stop.Script(code, command+": "+result.Err.Error()+"\n"+result.Output)
}

func splitWords(text string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false
	quote := rune(0)

	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quote == '"' && r == '\\' && i+1 < len(runes) && runes[i+1] == '"':
			i++
			word.WriteRune('"')
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote = r
			inWord = true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, errors.New("missing closing quote in command: " + text)
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}
