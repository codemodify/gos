package execute

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"gos-build/gos/exit"
	"gos-build/gos/stop"
)

// timeToClose is how long output is still read after a command was killed:
// something it started may keep the pipe open.
const timeToClose = 2 * time.Second

// command is a command with its pipes. gos reads the output itself, and not
// through os/exec, so waiting for the command and for its output are separate.
type command struct {
	cmd    *exec.Cmd
	ctx    context.Context
	cancel func()
	group  bool

	theirs []*os.File // the command's ends, closed once it has them
	copies []pipeCopy
	copied chan struct{} // closed when all the output is read

	mutex  sync.Mutex
	ended  bool
	forget func() // takes back the cleanup at the script's end
}

// pipeCopy copies what the command writes. The command's input is one too.
type pipeCopy struct {
	pipe *os.File // ours
	run  func()
	in   bool
}

func timeoutError(limit time.Duration) error {
	return fmt.Errorf("%w after %s", stop.ErrTimeout, limit)
}

func (thisRef execute) newCommand(cmdWithArgs string, args []string) (*command, error) {
	words, err := splitWords(cmdWithArgs)
	if err != nil {
		return nil, err
	}
	words = append(words, args...)
	if len(words) == 0 {
		return nil, errors.New("no command given")
	}

	result := &command{ctx: thisRef.ctx, cancel: func() {}, group: thisRef.group, copied: make(chan struct{})}
	if result.ctx == nil {
		result.ctx = context.Background()
	}
	if thisRef.limit > 0 {
		result.ctx, result.cancel = context.WithTimeoutCause(result.ctx, thisRef.limit, timeoutError(thisRef.limit))
	}

	program, err := thisRef.findProgram(words[0])
	if err != nil {
		result.cancel()
		return nil, err
	}
	cmd := exec.CommandContext(result.ctx, program, words[1:]...)
	cmd.Args[0] = words[0]
	cmd.Dir = thisRef.folder
	cmd.Env = thisRef.environment()
	cmd.ExtraFiles = thisRef.files
	cmd.Cancel = result.kill
	if thisRef.group {
		ownGroup(cmd)
	}
	result.cmd = cmd
	if thisRef.stdin != nil {
		text := *thisRef.stdin
		if err := result.readFrom(text); err != nil {
			result.cancel()
			return nil, err
		}
	}
	return result, nil
}

// environment is nil when the command gets the script's own.
func (thisRef execute) environment() []string {
	if !thisRef.clean && len(thisRef.env) == 0 {
		return nil
	}
	env := []string{}
	if thisRef.clean {
		keep := []string{"HOME", "PATH"}
		if runtime.GOOS == "windows" { // programs there don't start without these
			keep = append(keep, "USERPROFILE", "PATHEXT", "SYSTEMROOT", "TEMP", "TMP")
		}
		for _, name := range keep {
			if value, ok := os.LookupEnv(name); ok {
				env = append(env, name+"="+value)
			}
		}
	} else {
		env = os.Environ()
	}
	return append(env, thisRef.env...)
}

// findProgram looks for a program in the PATH that Env gives, if it does.
func (thisRef execute) findProgram(name string) (string, error) {
	if strings.ContainsRune(filepath.ToSlash(name), '/') {
		return name, nil
	}
	path, given := "", false
	for _, variable := range thisRef.env {
		key, value, _ := strings.Cut(variable, "=")
		if key == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(key, "PATH") {
			path, given = value, true
		}
	}
	if !given {
		return name, nil
	}
	for _, folder := range filepath.SplitList(path) {
		if filepath.IsAbs(folder) {
			if found, err := exec.LookPath(filepath.Join(folder, name)); err == nil {
				return found, nil
			}
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

func (thisRef *command) writeStdoutTo(writer io.Writer) error {
	theirs, err := thisRef.outputPipe(writer)
	if err == nil {
		thisRef.cmd.Stdout = theirs
	}
	return err
}

func (thisRef *command) writeStderrTo(writer io.Writer) error {
	theirs, err := thisRef.outputPipe(writer)
	if err == nil {
		thisRef.cmd.Stderr = theirs
	}
	return err
}

// writeTo sends the output to stdout and stderr, or all of it to stdout.
func (thisRef *command) writeTo(stdout, stderr io.Writer) error {
	if err := thisRef.writeStdoutTo(stdout); err != nil {
		return err
	}
	if stderr == nil {
		thisRef.cmd.Stderr = thisRef.cmd.Stdout
		return nil
	}
	return thisRef.writeStderrTo(stderr)
}

func (thisRef *command) outputPipe(writer io.Writer) (*os.File, error) {
	ours, theirs, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	thisRef.theirs = append(thisRef.theirs, theirs)
	thisRef.copies = append(thisRef.copies, pipeCopy{pipe: ours, run: func() { io.Copy(writer, ours) }})
	return theirs, nil
}

func (thisRef *command) readFrom(text string) error {
	theirs, ours, err := os.Pipe()
	if err != nil {
		return err
	}
	thisRef.cmd.Stdin = theirs
	thisRef.theirs = append(thisRef.theirs, theirs)
	thisRef.copies = append(thisRef.copies, pipeCopy{pipe: ours, in: true, run: func() { io.WriteString(ours, text) }})
	return nil
}

// pipeTo makes next read what this command writes.
func (thisRef *command) pipeTo(next *command) error {
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	thisRef.cmd.Stdout = writer
	thisRef.theirs = append(thisRef.theirs, writer)
	next.cmd.Stdin = reader
	next.theirs = append(next.theirs, reader)
	return nil
}

func (thisRef *command) closePipes() {
	for _, file := range thisRef.theirs {
		file.Close()
	}
	for _, pipeCopy := range thisRef.copies {
		pipeCopy.pipe.Close()
	}
}

// start starts the command and what copies its input and output.
func (thisRef *command) start() error {
	if thisRef.group {
		// before it runs: an interrupt in between must find it
		forget := exit.Before(func() { thisRef.kill() })
		thisRef.forget = sync.OnceFunc(forget)
	}
	thisRef.mutex.Lock()
	err := thisRef.cmd.Start()
	thisRef.mutex.Unlock()
	if err != nil {
		thisRef.closePipes()
		if thisRef.forget != nil {
			thisRef.forget()
		}
		if thisRef.ctx.Err() != nil {
			return thisRef.whyDone()
		}
		return err
	}
	for _, file := range thisRef.theirs {
		file.Close()
	}

	var output sync.WaitGroup
	for _, pipeCopy := range thisRef.copies {
		if !pipeCopy.in {
			output.Add(1)
		}
		go func() {
			pipeCopy.run()
			pipeCopy.pipe.Close()
			if !pipeCopy.in {
				output.Done()
			}
		}()
	}
	go func() {
		output.Wait()
		close(thisRef.copied)
	}()
	return nil
}

// wait waits for the command itself, not for its output.
func (thisRef *command) wait() Result {
	err := thisRef.cmd.Wait()

	thisRef.mutex.Lock()
	thisRef.ended = true
	if thisRef.group {
		// at once: later, the group's number may be another one's
		killLeftBehind(thisRef.cmd)
		thisRef.forget()
	}
	thisRef.mutex.Unlock()

	result := Result{ExitCode: -1, Err: err}
	if thisRef.cmd.ProcessState != nil {
		result.ExitCode = thisRef.cmd.ProcessState.ExitCode()
	}
	if err != nil && thisRef.ctx.Err() != nil {
		result.ExitCode, result.Err = -1, thisRef.whyDone()
	}
	return result
}

// waitForOutput waits for the command and for all its output. When it was
// killed, something it started may still write: that is not waited for long.
func (thisRef *command) waitForOutput() Result {
	result := thisRef.wait()
	select {
	case <-thisRef.copied:
		return result
	case <-thisRef.ctx.Done():
	}
	select {
	case <-thisRef.copied:
	case <-time.After(timeToClose):
		for _, pipeCopy := range thisRef.copies {
			pipeCopy.pipe.Close()
		}
		<-thisRef.copied
	}
	if result.Err == nil {
		result = Result{ExitCode: -1, Err: thisRef.whyDone()}
	}
	return result
}

// whyDone is why the context killed the command.
func (thisRef *command) whyDone() error {
	if cause := context.Cause(thisRef.ctx); !errors.Is(cause, context.DeadlineExceeded) {
		return cause
	}
	return stop.ErrTimeout
}

func (thisRef *command) failed(err error) Result {
	return Result{ExitCode: -1, Err: err}
}

// kill kills the command, and its group if it has one. It does nothing once
// the command ended.
func (thisRef *command) kill() error {
	return thisRef.signal(os.Kill)
}

func (thisRef *command) signal(sig os.Signal) error {
	thisRef.mutex.Lock()
	defer thisRef.mutex.Unlock()
	if thisRef.ended || thisRef.cmd.Process == nil {
		return os.ErrProcessDone
	}
	if thisRef.group {
		return signalGroup(thisRef.cmd, sig)
	}
	return signalOne(thisRef.cmd, sig)
}

// lockedWriter lets stdout and stderr share a buffer.
type lockedWriter struct {
	mutex sync.Mutex
	to    io.Writer
}

func (thisRef *lockedWriter) Write(data []byte) (int, error) {
	thisRef.mutex.Lock()
	defer thisRef.mutex.Unlock()
	return thisRef.to.Write(data)
}
