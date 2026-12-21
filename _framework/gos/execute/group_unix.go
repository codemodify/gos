//go:build unix

package execute

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func signalOne(cmd *exec.Cmd, sig os.Signal) error {
	return cmd.Process.Signal(sig)
}

func signalGroup(cmd *exec.Cmd, sig os.Signal) error {
	number, ok := sig.(syscall.Signal)
	if !ok {
		return errors.New("unknown signal")
	}
	err := syscall.Kill(-cmd.Process.Pid, number)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	// macOS says so when only ended processes are left
	if errors.Is(err, syscall.EPERM) && cmd.Process.Signal(syscall.Signal(0)) != nil {
		return os.ErrProcessDone
	}
	return err
}

// killLeftBehind kills what a command that just ended left running.
func killLeftBehind(cmd *exec.Cmd) {
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
