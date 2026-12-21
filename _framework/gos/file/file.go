package file

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"gos-build/gos/stop"
)

// File has short calls for files and folders. They stop the script on a
// failure: use Go's os package to handle it yourself.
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
	// Find lists the files that match a pattern such as "logs/*.txt". In
	// "src/**/*.go", ** stands for any number of folders, also none, except
	// hidden ones such as .git.
	Find(pattern string) []string
	// Walk calls fn for root and for everything in it. When fn returns
	// fs.SkipDir for a folder, what is in it is left out. Any other error stops
	// the script.
	Walk(root string, fn func(path string, entry fs.DirEntry) error)
	// Copy copies a file, with its permissions, over the one that to names.
	Copy(from string, to string)
	// CopyDir copies what is in a folder into another one, which is created if
	// needed. Files that are there already are replaced, other ones stay.
	CopyDir(from string, to string)
	// Move renames a file or folder, also to another disk.
	Move(from string, to string)
	// Remove removes a file or an empty folder.
	Remove(path string)
	// RemoveAll removes a file or a folder with everything in it. It is fine
	// when there is none.
	RemoveAll(path string)
	// MkdirAll creates a folder, and those above it if needed.
	MkdirAll(path string)
	// Temp creates an empty folder that is removed when the script ends, also
	// when it is stopped.
	Temp() string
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
