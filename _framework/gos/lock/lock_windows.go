package lock

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

const (
	failImmediately = 1
	exclusive       = 2
	errLocked       = syscall.Errno(33) // ERROR_LOCK_VIOLATION
)

func lockFile(file *os.File, wait bool) (bool, error) {
	how := uintptr(exclusive)
	if !wait {
		how |= failImmediately
	}
	var from syscall.Overlapped
	done, _, err := lockFileEx.Call(file.Fd(), how, 0, 1, 0, uintptr(unsafe.Pointer(&from)))
	if done != 0 {
		return true, nil
	}
	if !wait && (errors.Is(err, errLocked) || errors.Is(err, syscall.ERROR_IO_PENDING)) {
		return false, nil
	}
	return false, err
}
