package execute

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// Process is a command that runs next to the script. It keeps running when the
// script ends, unless it was started with Group.
type Process struct {
	Pid int

	how     execute
	name    string
	command *command
	log     teeLog
	input   *os.File // nil when Stdin gave the input
	output  lockedWriter
	stdout  *lineReader
	stderr  *lineReader
	all     bytes.Buffer
	ended   chan struct{}
	result  Result // once ended is closed
}

func (thisRef execute) Start(cmdWithArgs string, args ...string) *Process {
	name := describe(cmdWithArgs, args)
	process, err := thisRef.start(name, cmdWithArgs, args)
	if err != nil {
		thisRef.stopIfFailed(name, Result{ExitCode: -1, Err: err})
	}
	return process
}

func (thisRef execute) start(name, cmdWithArgs string, args []string) (*Process, error) {
	log, err := thisRef.openLog()
	if err != nil {
		return nil, err
	}
	command, err := thisRef.newCommand(cmdWithArgs, args)
	if err != nil {
		log.Close()
		return nil, err
	}
	process := &Process{how: thisRef, name: name, command: command, log: log, ended: make(chan struct{}),
		stdout: newLineReader(), stderr: newLineReader()}
	process.output.to = &process.all
	abandon := func(err error) (*Process, error) {
		command.closePipes()
		command.cancel()
		log.Close()
		return nil, err
	}

	if err := command.writeTo(log.with(io.MultiWriter(&process.output, process.stdout)),
		log.with(io.MultiWriter(&process.output, process.stderr))); err != nil {
		return abandon(err)
	}
	// Lines ends with stdout, whatever stderr does
	read := command.copies[len(command.copies)-2].run
	command.copies[len(command.copies)-2].run = func() { read(); process.stdout.end() }
	if thisRef.stdin == nil {
		theirs, ours, err := os.Pipe()
		if err != nil {
			return abandon(err)
		}
		command.cmd.Stdin = theirs
		command.theirs = append(command.theirs, theirs)
		process.input = ours
	}
	if err := command.start(); err != nil {
		if process.input != nil {
			process.input.Close()
		}
		return abandon(err)
	}
	process.Pid = command.cmd.Process.Pid

	go func() {
		result := command.wait()
		// what it wrote before it ended is there already. What it started may
		// go on writing: that still reaches Lines and the file of Tee
		select {
		case <-command.copied:
		case <-time.After(time.Second):
		}
		process.output.mutex.Lock()
		result.Output = trimEnd(process.all.String())
		process.output.mutex.Unlock()
		result.Stdout, result.Stderr = trimEnd(process.stdout.text()), trimEnd(process.stderr.text())
		process.result = result
		close(process.ended)

		command.cancel()
		if process.input != nil {
			process.input.Close()
		}
		<-command.copied
		log.Close()
	}()
	return process, nil
}

// Wait waits until the command ends, and returns how it ended. It doesn't stop
// the script on a failure. With a limit it waits no longer than that: the
// command goes on, .Err is gos.ErrTimeout, and you can call Wait again.
func (thisRef *Process) Wait(limit ...time.Duration) Result {
	if len(limit) > 0 {
		timer := time.NewTimer(limit[0])
		defer timer.Stop()
		select {
		case <-thisRef.ended:
		case <-timer.C:
			return Result{ExitCode: -1, Err: timeoutError(limit[0])}
		}
	}
	<-thisRef.ended
	return thisRef.result
}

// Running tells whether the command has not ended yet.
func (thisRef *Process) Running() bool {
	select {
	case <-thisRef.ended:
		return false
	default:
		return true
	}
}

// Signal sends a signal, such as syscall.SIGTERM. With Group, all of the group
// gets it. It does nothing once the command ended. Windows only knows os.Kill.
func (thisRef *Process) Signal(sig os.Signal) {
	if err := thisRef.command.signal(sig); err != nil && !errors.Is(err, os.ErrProcessDone) {
		thisRef.how.stopIfFailed(thisRef.name, Result{ExitCode: -1, Err: err})
	}
}

// Kill ends the command at once. With Group, all that it started too.
func (thisRef *Process) Kill() {
	thisRef.Signal(os.Kill)
}

// Lines gives the lines of stdout as they come, and is closed after the last
// one. It is always the same channel, so a loop can go on where another one
// stopped.
func (thisRef *Process) Lines() <-chan string {
	return thisRef.stdout.lines()
}

// Write sends a line to the command's input. It stops the script when the
// command doesn't read it any more.
func (thisRef *Process) Write(line string) {
	if err := thisRef.WriteCatchErr(line); err != nil {
		thisRef.how.stopIfFailed(thisRef.name, Result{ExitCode: -1, Err: err})
	}
}

// WriteCatchErr is Write, but lets the script handle a failure.
func (thisRef *Process) WriteCatchErr(line string) error {
	if thisRef.input == nil {
		return errors.New("its input is the text of Stdin")
	}
	_, err := io.WriteString(thisRef.input, line+"\n")
	return err
}

// CloseInput tells the command that no more input comes. Many commands, such as
// sort, wait for that.
func (thisRef *Process) CloseInput() {
	if thisRef.input != nil {
		thisRef.input.Close()
	}
}

// lineReader keeps what a command writes, and hands out its lines.
type lineReader struct {
	mutex   sync.Mutex
	more    *sync.Cond
	all     bytes.Buffer
	ended   bool
	started sync.Once
	channel chan string
}

func newLineReader() *lineReader {
	result := &lineReader{channel: make(chan string)}
	result.more = sync.NewCond(&result.mutex)
	return result
}

func (thisRef *lineReader) Write(data []byte) (int, error) {
	thisRef.mutex.Lock()
	defer thisRef.mutex.Unlock()
	thisRef.more.Broadcast()
	return thisRef.all.Write(data)
}

func (thisRef *lineReader) end() {
	thisRef.mutex.Lock()
	defer thisRef.mutex.Unlock()
	thisRef.ended = true
	thisRef.more.Broadcast()
}

func (thisRef *lineReader) text() string {
	thisRef.mutex.Lock()
	defer thisRef.mutex.Unlock()
	return thisRef.all.String()
}

func (thisRef *lineReader) lines() <-chan string {
	thisRef.started.Do(func() {
		go func() {
			defer close(thisRef.channel)
			for at := 0; ; {
				line, size := thisRef.next(at)
				if size == 0 {
					return
				}
				at += size
				thisRef.channel <- strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			}
		}()
	})
	return thisRef.channel
}

// next waits for the line that starts at this place. Its size is 0 at the end.
func (thisRef *lineReader) next(at int) (string, int) {
	thisRef.mutex.Lock()
	defer thisRef.mutex.Unlock()
	searched := at
	for {
		data := thisRef.all.Bytes()
		if end := bytes.IndexByte(data[searched:], '\n'); end != -1 {
			end += searched + 1
			return string(data[at:end]), end - at
		}
		if thisRef.ended {
			return string(data[at:]), len(data) - at
		}
		searched = len(data)
		thisRef.more.Wait()
	}
}
