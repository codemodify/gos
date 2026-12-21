package file

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"gos-build/gos/stop"
)

func (thisRef *file) Find(pattern string) []string {
	parts := strings.Split(filepath.ToSlash(pattern), "/")
	first := slices.Index(parts, "**")
	if first == -1 {
		paths, err := filepath.Glob(pattern)
		stop.IfErr(err)
		return paths
	}
	for _, part := range parts {
		_, err := filepath.Match(part, "")
		stop.IfErr(err)
	}

	// what is before ** says where to start
	roots := []string{"."}
	if first > 0 {
		start := strings.Join(parts[:first], "/")
		if start == "" {
			start = "/"
		} else if strings.HasSuffix(start, ":") {
			start += "/" // C:/
		}
		var err error
		roots, err = filepath.Glob(filepath.FromSlash(start))
		stop.IfErr(err)
	}

	var found []string
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil // removed meanwhile
				}
				return err
			}
			if path == root {
				return nil
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			if matches(parts[first:], strings.Split(filepath.ToSlash(relative), "/")) {
				found = append(found, path)
			}
			return nil
		})
		stop.IfErr(err)
	}
	return found
}

// matches tells whether the parts of a path match those of a pattern.
func matches(pattern, path []string) bool {
	if len(pattern) == 0 || len(path) == 0 {
		return len(pattern) == 0 && len(path) == 0
	}
	if pattern[0] != "**" {
		ok, _ := filepath.Match(pattern[0], path[0])
		return ok && matches(pattern[1:], path[1:])
	}
	if len(pattern) == 1 { // everything below, except in hidden folders
		return !slices.ContainsFunc(path[:len(path)-1], isHidden)
	}
	return matches(pattern[1:], path) || !isHidden(path[0]) && matches(pattern, path[1:])
}

func isHidden(name string) bool {
	return strings.HasPrefix(name, ".")
}

func (thisRef *file) Walk(root string, fn func(path string, entry fs.DirEntry) error) {
	stop.IfErr(filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return fn(path, entry)
	}))
}
