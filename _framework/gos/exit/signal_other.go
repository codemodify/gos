//go:build !unix

package exit

import "os"

func endBySignal(sig os.Signal) {
	os.Exit(signalCode(sig))
}
