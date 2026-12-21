//go:build unix

package exit

import (
	"os"
	"os/signal"
	"syscall"
	"time"
)

// endBySignal ends the script with the signal itself, so its starter sees what
// happened.
func endBySignal(sig os.Signal) {
	signal.Reset(sig)
	if number, ok := sig.(syscall.Signal); ok {
		syscall.Kill(os.Getpid(), number)
		time.Sleep(time.Second)
	}
	os.Exit(signalCode(sig))
}
