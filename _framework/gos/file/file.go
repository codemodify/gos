package file

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gos-build/gos/stop"
)

// File has short calls for text files. They stop the script on a failure: use
// Go's os package to handle it yourself.
type File interface {
	// Read returns the whole file.
	Read(path string) string
	// Lines returns the file's lines, without their line ends.
	Lines(path string) []string
	// Write replaces what the file holds, and creates it if needed.
	Write(path string, text string)
	// Append adds text at the end of the file, and creates it if needed.
	Append(path string, text string)
	// Exists tells whether there is a file or folder at path.
	Exists(path string) bool
	// Find lists the files that match a pattern such as "logs/*.txt".
	Find(pattern string) []string
}

type file struct{}

func NewFile() File {
	return &file{}
}

func (thisRef *file) Read(path string) string {
	data, err := os.ReadFile(path)
	stop.IfErr(err)
	return string(data)
}

func (thisRef *file) Lines(path string) []string {
	text := strings.ReplaceAll(thisRef.Read(path), "\r\n", "\n")
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

func (thisRef *file) Write(path string, text string) {
	stop.IfErr(os.WriteFile(path, []byte(text), 0644))
}

func (thisRef *file) Append(path string, text string) {
	target, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	stop.IfErr(err)
	_, err = target.WriteString(text)
	stop.IfErr(errors.Join(err, target.Close()))
}

func (thisRef *file) Exists(path string) bool {
	_, err := os.Stat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		stop.IfErr(err)
	}
	return err == nil
}

func (thisRef *file) Find(pattern string) []string {
	paths, err := filepath.Glob(pattern)
	stop.IfErr(err)
	return paths
}
