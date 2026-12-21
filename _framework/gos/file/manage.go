package file

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"gos-build/gos/exit"
	"gos-build/gos/stop"
)

func (thisRef *file) Copy(from string, to string) {
	stop.IfErr(copyFile(from, to))
}

func (thisRef *file) CopyDir(from string, to string) {
	stop.IfErr(copyFolder(from, to))
}

func (thisRef *file) Move(from string, to string) {
	err := os.Rename(from, to)
	if isOtherDisk(err) {
		err = moveToOtherDisk(from, to)
	}
	stop.IfErr(err)
}

func (thisRef *file) Remove(path string) {
	stop.IfErr(os.Remove(path))
}

func (thisRef *file) RemoveAll(path string) {
	stop.IfErr(os.RemoveAll(path))
}

func (thisRef *file) MkdirAll(path string) {
	stop.IfErr(os.MkdirAll(path, 0755))
}

func (thisRef *file) Temp() string {
	folder, err := os.MkdirTemp("", "gos-")
	stop.IfErr(err)
	exit.Before(func() {
		if os.RemoveAll(folder) == nil {
			return
		}
		// a folder in it may be read-only, as in Go's module cache
		filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
			if entry != nil && entry.IsDir() {
				os.Chmod(path, 0700)
			}
			return nil
		})
		os.RemoveAll(folder)
	})
	return folder
}

func copyFile(from, to string) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a folder: use gos.File.CopyDir", from)
	}
	if existing, err := os.Stat(to); err == nil {
		if existing.IsDir() {
			return fmt.Errorf("%s is a folder: name the file to copy to", to)
		}
		if os.SameFile(info, existing) {
			return fmt.Errorf("%s and %s are the same file", from, to)
		}
	}
	target, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm()|0200)
	if err != nil {
		return err
	}
	_, err = io.Copy(target, source)
	if err = errors.Join(err, target.Close()); err != nil {
		return err
	}
	return os.Chmod(to, info.Mode().Perm())
}

func copyFolder(from, to string) error {
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder: use gos.File.Copy", from)
	}
	if inside, err := isInside(from, to); err != nil {
		return err
	} else if inside {
		return fmt.Errorf("can't copy %s into itself, to %s", from, to)
	}

	type folder struct {
		path string
		mode fs.FileMode
	}
	var folders []folder
	err = filepath.WalkDir(from+string(filepath.Separator), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, relative)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			folders = append(folders, folder{target, info.Mode().Perm()})
			return os.MkdirAll(target, info.Mode().Perm()|0700)
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			return copyFile(path, target)
		}
		return fmt.Errorf("can't copy %s: it is not a file, folder or link", path)
	})
	if err != nil {
		return err
	}
	// last: a read-only folder takes no files
	for _, folder := range slices.Backward(folders) {
		if err := os.Chmod(folder.path, folder.mode); err != nil {
			return err
		}
	}
	return nil
}

// isInside tells whether path is folder or something in it.
func isInside(folder, path string) (bool, error) {
	folder, err := filepath.Abs(folder)
	if err != nil {
		return false, err
	}
	if real, err := filepath.EvalSymlinks(folder); err == nil {
		folder = real
	}
	if path, err = filepath.Abs(path); err != nil {
		return false, err
	}
	// the part of the path that exists may go through links
	rest := ""
	for at := path; ; at = filepath.Dir(at) {
		if real, err := filepath.EvalSymlinks(at); err == nil {
			path = filepath.Join(real, rest)
			break
		}
		if at == filepath.Dir(at) {
			break
		}
		rest = filepath.Join(filepath.Base(at), rest)
	}
	relative, err := filepath.Rel(folder, path)
	if err != nil {
		return false, nil // on another disk
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)), nil
}

func isOtherDisk(err error) bool {
	const windowsNotSameDevice = syscall.Errno(17)
	return errors.Is(err, syscall.EXDEV) || runtime.GOOS == "windows" && errors.Is(err, windowsNotSameDevice)
}

// moveToOtherDisk copies next to the final place first, so a failure leaves
// both ends as they were.
func moveToOtherDisk(from, to string) error {
	info, err := os.Lstat(from)
	if err != nil {
		return err
	}
	folder, err := os.MkdirTemp(filepath.Dir(to), ".gos-move-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(folder)

	copied := filepath.Join(folder, "copy")
	switch {
	case info.IsDir():
		err = copyFolder(from, copied)
	case info.Mode()&fs.ModeSymlink != 0:
		var link string
		if link, err = os.Readlink(from); err == nil {
			err = os.Symlink(link, copied)
		}
	case info.Mode().IsRegular():
		err = copyFile(from, copied)
	default:
		err = fmt.Errorf("can't move %s to another disk: it is not a file, folder or link", from)
	}
	if err != nil {
		return err
	}
	if err := os.Rename(copied, to); err != nil {
		return err
	}
	return os.RemoveAll(from)
}
