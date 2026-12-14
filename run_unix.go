//go:build unix

package main

import (
	"os"
	"syscall"
)

// runBinary replaces this process with the script, so signals, the terminal
// and the exit code are the script's own. It only returns on failure. args[0]
// is the name the script sees for itself.
func runBinary(binary string, args []string) (int, error) {
	return 1, syscall.Exec(binary, args, os.Environ())
}
