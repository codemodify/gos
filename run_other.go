//go:build !unix

package main

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
)

// runBinary runs the script and returns its exit code. args[0] is the
// name the script sees for itself.
func runBinary(binary string, args []string) (int, error) {
	// Ctrl-C reaches the script too, and it decides what to do
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)

	cmd := exec.Command(binary)
	cmd.Args = args
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	err := cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return 0, err
}
