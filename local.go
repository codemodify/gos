package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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

// localCode is the code on this machine that a script builds with.
type localCode struct {
	modules []localModule
	work    string // the go.work named by a //gos:work line, or ""
}

// isLocal tells whether what follows an import's @ is a folder, not a version.
func isLocal(version string) bool {
	return version == "." || version == ".." || strings.HasPrefix(version, "./") ||
		strings.HasPrefix(version, "../") || strings.HasPrefix(version, "~/") || filepath.IsAbs(version)
}

// localPath makes a path in a script absolute: ~ is the home folder, and a
// relative path starts at the script's folder.
func localPath(script, path string) (string, error) {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		home, err := os.UserHomeDir()
		return filepath.Join(home, rest), err
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	return filepath.Abs(filepath.Join(filepath.Dir(script), path))
}

var workLine = regexp.MustCompile(`(?m)^//gos:work[ \t]+(.*?)[ \t\r]*$`)

// findWork gives the go.work that a script's //gos:work line names, or "".
func findWork(name string, script []byte) (string, error) {
	lines := workLine.FindAllSubmatch(script, -1)
	if len(lines) == 0 {
		return "", nil
	}
	if len(lines) > 1 {
		return "", fmt.Errorf("%s: more than one //gos:work line", name)
	}
	work, err := localPath(name, string(lines[0][1]))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(work)
	if err == nil && info.IsDir() {
		work = filepath.Join(work, "go.work")
		_, err = os.Stat(work)
	}
	if err != nil {
		return "", fmt.Errorf("//gos:work: %w", err)
	}
	return work, nil
}

// findLocalModule gives the module in folder, which must hold importPath.
func findLocalModule(script, importPath, folder string) (localModule, error) {
	folder, err := localPath(script, folder)
	if err != nil {
		return localModule{}, err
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

// findLocalCode lists the local modules a script names, reading only its
// imports: the cache asks this at every run.
func findLocalCode(name string, script []byte) (localCode, error) {
	var found localCode
	var err error
	if found.work, err = findWork(name, script); err != nil {
		return found, err
	}
	src := rewriteSyntax(script)
	if tokens := scanTokens(src); len(tokens) == 0 || tokens[0].tok != token.PACKAGE {
		src = append([]byte("package main\n"), src...)
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly)
	if err != nil {
		return found, nil // the build shows it, with the script's lines
	}
	for _, spec := range file.Imports {
		importPath, _ := strconv.Unquote(spec.Path.Value)
		withoutVersion, version, ok := strings.Cut(importPath, "@")
		if !ok || !isLocal(version) {
			continue
		}
		module, err := findLocalModule(name, withoutVersion, version)
		if err != nil {
			return found, err
		}
		found.modules = addLocal(found.modules, module)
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

// goMod returns the lines that make go build with the local code: the modules
// the script names, and with a go.work, every module of it.
func (code localCode) goMod() (string, error) {
	var lines strings.Builder
	replaced := map[string]bool{}
	replace := func(module localModule) {
		if !replaced[module.path] {
			replaced[module.path] = true
			fmt.Fprintf(&lines, "replace %s => %s\n", module.path, strconv.Quote(filepath.ToSlash(module.folder)))
		}
	}
	for _, module := range code.modules {
		fmt.Fprintf(&lines, "require %s v0.0.0\n", module.path)
		replace(module)
	}
	if code.work == "" {
		return lines.String(), nil
	}

	work, err := readWork(code.work)
	if err != nil {
		return "", err
	}
	for _, module := range work.modules {
		replace(module)
	}
	for _, line := range work.Replace {
		if replaced[line.Old.Path] {
			continue // the workspace has the module itself
		}
		target := line.New.Path
		if line.New.Version == "" { // a folder
			if target, err = localPath(code.work, target); err != nil {
				return "", err
			}
			target = filepath.ToSlash(target)
		}
		fmt.Fprintf(&lines, "replace %s %s => %s %s\n", line.Old.Path, line.Old.Version, strconv.Quote(target), line.New.Version)
	}
	return lines.String(), nil
}

// goSum collects the checksums the local code already has, so go doesn't look
// them up again.
func (code localCode) goSum() (string, error) {
	var files []string
	for _, module := range code.modules {
		files = append(files, filepath.Join(module.folder, "go.sum"))
	}
	if code.work != "" {
		work, err := readWork(code.work)
		if err != nil {
			return "", err
		}
		files = append(files, code.work+".sum")
		for _, module := range work.modules {
			files = append(files, filepath.Join(module.folder, "go.sum"))
		}
	}
	seen := map[string]bool{}
	var all strings.Builder
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		for line := range strings.Lines(string(data)) {
			line = strings.TrimSpace(line)
			if line != "" && !seen[line] {
				seen[line] = true
				all.WriteString(line + "\n")
			}
		}
	}
	return all.String(), nil
}

// workspace is what gos reads from a go.work.
type workspace struct {
	Use     []struct{ DiskPath string }
	Replace []struct {
		Old, New struct{ Path, Version string }
	}
	modules []localModule // those of Use
}

func readWork(file string) (workspace, error) {
	var work workspace
	data, err := goCommand(filepath.Dir(file), hostEnv(), "work", "edit", "-json", file)
	if err != nil {
		return work, err
	}
	if err := json.Unmarshal([]byte(data), &work); err != nil {
		return work, err
	}
	for _, use := range work.Use {
		folder, err := localPath(file, use.DiskPath)
		if err != nil {
			return work, err
		}
		modulePath, err := readModulePath(filepath.Join(folder, "go.mod"))
		if err != nil {
			return work, fmt.Errorf("%s: %w", file, err)
		}
		work.modules = append(work.modules, localModule{modulePath, folder})
	}
	return work, nil
}

// workHint suggests a //gos:work line when a build with a local module failed
// and the module is part of a workspace.
func (code localCode) workHint() string {
	if code.work != "" {
		return ""
	}
	for _, module := range code.modules {
		for folder := module.folder; ; folder = filepath.Dir(folder) {
			work := filepath.Join(folder, "go.work")
			if _, err := os.Stat(work); err == nil {
				return "\nif " + module.path + " needs other modules of its workspace, add this line to the script:\n//gos:work " + work
			}
			if folder == filepath.Dir(folder) {
				break
			}
		}
	}
	return ""
}

// hashFolder writes every file of a local module into hash, so a change there
// builds the script again. Hidden folders, tests and the modules inside it are
// left out.
func hashFolder(hash io.Writer, folder string) error {
	return filepath.WalkDir(folder, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if file == folder {
				return nil
			}
			if strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(file, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		relative, err := filepath.Rel(folder, file)
		if err != nil {
			return err
		}
		return hashFile(hash, relative, file)
	})
}

func hashFile(hash io.Writer, name, file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	fmt.Fprintf(hash, "%d\n%s%d\n", len(name), name, len(data))
	_, err = hash.Write(data)
	return err
}
