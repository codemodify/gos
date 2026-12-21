//go:build !unix

package execute

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

func ownGroup(cmd *exec.Cmd) {}

func signalGroup(cmd *exec.Cmd, sig os.Signal) error {
	if sig == os.Kill {
		// Windows has no groups: taskkill follows who started whom
		if exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run() == nil {
			return nil
		}
	}
	return signalOne(cmd, sig)
}

func signalOne(cmd *exec.Cmd, sig os.Signal) error {
	err := cmd.Process.Signal(sig)
	// what Windows says about a command of ours that just ended
	if sig == os.Kill && (errors.Is(err, syscall.EINVAL) || errors.Is(err, os.ErrPermission)) {
		return os.ErrProcessDone
	}
	return err
}

func killLeftBehind(cmd *exec.Cmd) {}
