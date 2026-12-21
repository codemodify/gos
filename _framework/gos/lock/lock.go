// Package lock has locks between programs.
package lock

import (
	"fmt"
	"os"
	"sync"
	"time"

	"gos-build/gos/stop"
)

// FileLock is a lock on a file, which is created if needed. It is an flock:
// flock(1) and Python's fcntl.flock see it, and it sees theirs. The system
// releases it when the script ends, however it ends.
type FileLock struct {
	path  string
	mutex sync.Mutex
	file  *os.File // nil when it isn't held
}

// held keeps the files of locks from being closed while they are held.
var held sync.Map

func New(path string) *FileLock {
	return &FileLock{path: path}
}

// Try takes the lock if nobody holds it, and tells whether it did.
func (thisRef *FileLock) Try() bool {
	taken, err := thisRef.take(false)
	stop.IfErr(err)
	return taken
}

// Wait takes the lock as soon as it is free. With a limit, it stops the script
// when that takes longer.
func (thisRef *FileLock) Wait(limit ...time.Duration) {
	stop.IfErr(thisRef.WaitCatchErr(limit...))
}

// WaitCatchErr is Wait, but lets the script handle a failure: gos.ErrTimeout
// when it took too long.
func (thisRef *FileLock) WaitCatchErr(limit ...time.Duration) error {
	if len(limit) == 0 {
		_, err := thisRef.take(true)
		return err
	}
	deadline := time.Now().Add(limit[0])
	for {
		taken, err := thisRef.take(false)
		if taken || err != nil {
			return err
		}
		left := time.Until(deadline)
		if left <= 0 {
			return fmt.Errorf("lock %s: %w after %s", thisRef.path, stop.ErrTimeout, limit[0])
		}
		time.Sleep(min(left, 50*time.Millisecond))
	}
}

// Unlock lets others have the lock.
func (thisRef *FileLock) Unlock() {
	thisRef.mutex.Lock()
	defer thisRef.mutex.Unlock()
	if thisRef.file != nil {
		held.Delete(thisRef.file)
		thisRef.file.Close()
		thisRef.file = nil
	}
}

func (thisRef *FileLock) take(wait bool) (bool, error) {
	thisRef.mutex.Lock()
	alreadyHeld := thisRef.file != nil
	thisRef.mutex.Unlock()
	if alreadyHeld {
		return false, fmt.Errorf("lock %s: this script holds it already", thisRef.path)
	}

	file, err := os.OpenFile(thisRef.path, os.O_RDONLY|os.O_CREATE, 0644)
	if err != nil {
		return false, err
	}
	taken, err := lockFile(file, wait)
	if !taken || err != nil {
		file.Close()
		if err != nil {
			err = fmt.Errorf("lock %s: %w", thisRef.path, err)
		}
		return false, err
	}
	thisRef.mutex.Lock()
	defer thisRef.mutex.Unlock()
	thisRef.file = file
	held.Store(file, true)
	return true, nil
}
