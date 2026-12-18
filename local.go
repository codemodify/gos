package main

import (
	"bufio"
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// localModule is a module a script imports from a folder on this machine:
// import "example.com/tools/vm@../tools" builds with the module in ../tools, as it
// is there. The folder is the module's, with its go.mod, and is relative to the
// script's folder.
type localModule struct {
	path   string // the module's path, from its go.mod
	folder string // absolute
}

// isLocal tells whether what follows an import's @ is a folder, not a version.
func isLocal(version string) bool {
	return version == "." || version == ".." || strings.HasPrefix(version, "./") ||
		strings.HasPrefix(version, "../") || filepath.IsAbs(version)
}

// findLocalModule gives the module in folder, which must hold importPath.
func findLocalModule(script, importPath, folder string) (localModule, error) {
	if !filepath.IsAbs(folder) {
		at, err := filepath.Abs(filepath.Dir(script))
		if err != nil {
			return localModule{}, err
		}
		folder = filepath.Join(at, folder)
	}
	modulePath, err := readModulePath(filepath.Join(folder, "go.mod"))
	if err != nil {
		return localModule{}, fmt.Errorf("import %q: %w", importPath, err)
	}
	if importPath != modulePath && !strings.HasPrefix(importPath, modulePath+"/") {
		return localModule{}, fmt.Errorf("import %q: the module in %s is %s", importPath, folder, modulePath)
	}
	return localModule{modulePath, folder}, nil
}

// readModulePath gives what a go.mod's module line names.
func readModulePath(goMod string) (string, error) {
	file, err := os.Open(goMod)
	if err != nil {
		return "", err
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if rest, ok := strings.CutPrefix(line, "module"); ok && rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
			rest, _, _ = strings.Cut(rest, "//")
			rest = strings.TrimSpace(rest)
			if unquoted, err := strconv.Unquote(rest); err == nil {
				rest = unquoted
			}
			if rest != "" {
				return rest, nil
			}
		}
	}
	if err := lines.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("%s names no module", goMod)
}

// localImports lists the local modules a script imports, reading only its
// imports: the cache asks this at every run.
func localImports(name string, script []byte) ([]localModule, error) {
	src := rewriteSyntax(script)
	if tokens := scanTokens(src); len(tokens) == 0 || tokens[0].tok != token.PACKAGE {
		src = append([]byte("package main\n"), src...)
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly)
	if err != nil {
		return nil, nil // the build shows it, with the script's lines
	}
	var found []localModule
	for _, spec := range file.Imports {
		importPath, _ := strconv.Unquote(spec.Path.Value)
		withoutVersion, version, ok := strings.Cut(importPath, "@")
		if !ok || !isLocal(version) {
			continue
		}
		module, err := findLocalModule(name, withoutVersion, version)
		if err != nil {
			return nil, err
		}
		found = addLocal(found, module)
	}
	return found, nil
}

func addLocal(list []localModule, module localModule) []localModule {
	for _, have := range list {
		if have == module {
			return list
		}
	}
	return append(list, module)
}

// hashFolder writes every file of a local module into hash, so a change there
// builds the script again. Hidden folders, such as .git, are left out.
func hashFolder(hash io.Writer, folder string) error {
	return filepath.WalkDir(folder, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if file != folder && strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(folder, file)
		fmt.Fprintf(hash, "%d\n%s%d\n", len(relative), relative, len(data))
		_, err = io.Copy(hash, bytes.NewReader(data))
		return err
	})
}
