package archive

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// target is the folder an archive is unpacked into. Nothing is written outside
// it: names are checked, no file goes through a link, and os.Root refuses what
// would still lead out.
type target struct {
	folder string
	root   *os.Root
	links  []link // made last, so nothing is unpacked through them
}

type link struct {
	name string
	to   string
}

func unpack(in, folder string, run func(to *target) error) error {
	err := os.MkdirAll(folder, 0755)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()

	to := &target{folder: folder, root: root}
	if err = run(to); err == nil {
		err = to.makeLinks()
	}
	if err != nil {
		return fmt.Errorf("%s: %w", in, err)
	}
	return nil
}

// localName checks a name from an archive.
func localName(name string) (string, error) {
	local := filepath.FromSlash(name)
	if strings.HasPrefix(name, "/") || !filepath.IsLocal(local) || hasParent(name) {
		return "", fmt.Errorf("the name %q leads out of the folder", name)
	}
	return filepath.Clean(local), nil
}

func hasParent(name string) bool {
	for _, part := range strings.Split(filepath.ToSlash(name), "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// makeFolder makes a folder and those above it. All of them must be real ones.
func (thisRef *target) makeFolder(folder string) error {
	if folder == "." {
		return nil
	}
	if err := thisRef.makeFolder(filepath.Dir(folder)); err != nil {
		return err
	}
	if err := thisRef.root.Mkdir(folder, 0755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, err := thisRef.root.Lstat(folder)
	if err == nil && !info.IsDir() {
		err = fmt.Errorf("%s is not a folder", folder)
	}
	return err
}

func (thisRef *target) addFolder(name string) error {
	local, err := localName(name)
	if err != nil {
		return err
	}
	return thisRef.makeFolder(local)
}

// makeRoom makes the folder for a file or link, and removes what is there
// already.
func (thisRef *target) makeRoom(local string) error {
	if err := thisRef.makeFolder(filepath.Dir(local)); err != nil {
		return err
	}
	info, err := thisRef.root.Lstat(local)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a folder already", local)
	}
	return thisRef.root.Remove(local)
}

func (thisRef *target) addFile(name string, info fs.FileInfo, source io.Reader) error {
	local, err := localName(name)
	if err != nil {
		return err
	}
	if err := thisRef.makeRoom(local); err != nil {
		return err
	}
	file, err := thisRef.root.OpenFile(local, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644|info.Mode()&0111)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, source)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if info.ModTime().IsZero() {
		return nil
	}
	return os.Chtimes(filepath.Join(thisRef.folder, local), info.ModTime(), info.ModTime())
}

// addCopy unpacks a hard link: a copy of a file that is unpacked already.
func (thisRef *target) addCopy(name, of string) error {
	from, err := localName(of)
	if err != nil {
		return err
	}
	if local, err := localName(name); err != nil || local == from {
		return err
	}
	source, err := thisRef.root.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	return thisRef.addFile(name, info, source)
}

func (thisRef *target) addLink(name, to string) error {
	local, err := localName(name)
	if err != nil {
		return err
	}
	if !staysInside(filepath.ToSlash(local), to) {
		return fmt.Errorf("the link %s leads out of the folder, to %s", name, to)
	}
	thisRef.links = append(thisRef.links, link{local, to})
	return nil
}

// staysInside tells whether a link can only lead to something in the folder. A
// .. is fine at its start, where it means real folders. Later on it could
// follow another link.
func staysInside(name, to string) bool {
	if to == "" || strings.HasPrefix(to, "/") || filepath.IsAbs(to) || filepath.VolumeName(to) != "" || strings.Contains(to, `\`) {
		return false
	}
	rest := to
	for strings.HasPrefix(rest, "../") || strings.HasPrefix(rest, "./") || strings.HasPrefix(rest, "/") {
		_, rest, _ = strings.Cut(rest, "/")
	}
	if rest != ".." && hasParent(rest) {
		return false
	}
	return filepath.IsLocal(filepath.FromSlash(path.Join(path.Dir(name), to)))
}

func (thisRef *target) makeLinks() error {
	for _, link := range thisRef.links {
		if err := thisRef.makeRoom(link.name); err != nil {
			return err
		}
		if err := os.Symlink(filepath.FromSlash(link.to), filepath.Join(thisRef.folder, link.name)); err != nil {
			return err
		}
	}
	return nil
}
