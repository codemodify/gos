package execute

import (
	"errors"
	"gos-build/gos/stop"
	"os"
	"os/exec"
	"strings"
)

// Result is how a command ended.
type Result struct {
	Output   string // stdout and stderr together
	ExitCode int    // -1 when the command didn't start or was killed
	Err      error  // nil when the command succeeded
}

// Execute runs commands, without a shell. cmdWithArgs is split on spaces,
// 'single' and "double" quotes keep spaces, and \" is a quote inside double
// quotes. Each one of args is passed on as it is: use them for values such as
// file names.
type Execute interface {
	// Run returns the command's output. It stops the script if it fails.
	Run(cmdWithArgs string, args ...string) string
	// RunIgnoreErr returns the output, and goes on if the command fails.
	RunIgnoreErr(cmdWithArgs string, args ...string) string
	// RunCatchErr lets the script handle a failure.
	RunCatchErr(cmdWithArgs string, args ...string) Result
	// Interactive connects the command to the terminal: its output shows as
	// it comes, and it can ask for input. It stops the script if it fails.
	Interactive(cmdWithArgs string, args ...string)
	// Pipe starts a pipeline, where each command reads the output of the one
	// before it.
	Pipe(cmdWithArgs string, args ...string) Pipeline
}

type execute struct{}

func NewExecute() Execute {
	return &execute{}
}

func (thisRef *execute) Run(cmdWithArgs string, args ...string) string {
	result := thisRef.RunCatchErr(cmdWithArgs, args...)
	stopIfFailed(describe(cmdWithArgs, args), result)
	return result.Output
}

func (thisRef *execute) RunIgnoreErr(cmdWithArgs string, args ...string) string {
	return thisRef.RunCatchErr(cmdWithArgs, args...).Output
}

func (thisRef *execute) RunCatchErr(cmdWithArgs string, args ...string) Result {
	cmd, err := newCommand(cmdWithArgs, args)
	if err != nil {
		return Result{ExitCode: -1, Err: err}
	}
	output, err := cmd.CombinedOutput()
	return Result{Output: string(output), ExitCode: exitCode(cmd), Err: err}
}

func (thisRef *execute) Interactive(cmdWithArgs string, args ...string) {
	cmd, err := newCommand(cmdWithArgs, args)
	result := Result{ExitCode: -1, Err: err}
	if err == nil {
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		result.Err = cmd.Run()
		result.ExitCode = exitCode(cmd)
	}
	stopIfFailed(describe(cmdWithArgs, args), result)
}

func (thisRef *execute) Pipe(cmdWithArgs string, args ...string) Pipeline {
	return (&pipeline{}).Pipe(cmdWithArgs, args...)
}

func newCommand(cmdWithArgs string, args []string) (*exec.Cmd, error) {
	words, err := splitWords(cmdWithArgs)
	if err != nil {
		return nil, err
	}
	words = append(words, args...)
	if len(words) == 0 {
		return nil, errors.New("no command given")
	}
	return exec.Command(words[0], words[1:]...), nil
}

func exitCode(cmd *exec.Cmd) int {
	if cmd.ProcessState == nil {
		return -1
	}
	return cmd.ProcessState.ExitCode()
}

func describe(cmdWithArgs string, args []string) string {
	return strings.Join(append([]string{cmdWithArgs}, args...), " ")
}

func stopIfFailed(command string, result Result) {
	if result.Err == nil {
		return
	}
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
