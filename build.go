package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

//go:embed _framework
var embeddedFramework embed.FS

// unusedAfter is how long a built script stays cached without being run.
const unusedAfter = 30 * 24 * time.Hour

// buildScript returns the script's binary, building it only when the script,
// its path, the local code it builds with or gos itself changed since the last
// run.
func buildScript(cacheFolder string, name string, script []byte) (string, error) {
	key, code, err := cacheKey(name, script)
	if err != nil {
		return "", err
	}

	// the local modules that the last build used, also the ones that the
	// script's own modules import
	base := key
	modulesFile := ""
	if len(code.modules) > 0 || code.work != "" {
		modulesFile = filepath.Join(cacheFolder, key+".modules")
		data, err := os.ReadFile(modulesFile)
		if err == nil {
			key, err = localKey(key, code, strings.Split(string(data), "\n"))
		}
		if err != nil {
			key = "" // not built yet, or a module is gone
		}
	}
	if key != "" {
		binary := binaryPath(cacheFolder, key)
		if _, err := os.Stat(binary); err == nil {
			now := time.Now()
			for _, used := range []string{binary, modulesFile} {
				os.Chtimes(used, now, now) // keeps it from removeUnused
			}
			return binary, nil
		}
	}

	// built next to its final place, then renamed: a script started twice at
	// once never sees half a binary
	built := binaryPath(cacheFolder, fmt.Sprintf("%s.%d", base, os.Getpid()))
	build := hostBuild("-o", built)
	if modulesFile != "" {
		// hashed before go reads them: a change during the build is not missed
		build.beforeBuild = func(folders []string) error {
			if key, err = localKey(base, code, folders); err != nil {
				return err
			}
			list := built + ".modules"
			if err := os.WriteFile(list, []byte(strings.Join(folders, "\n")), 0600); err != nil {
				return err
			}
			return os.Rename(list, modulesFile)
		}
	}
	if err := compileScript(cacheFolder, name, script, build); err != nil {
		return "", err
	}
	binary := binaryPath(cacheFolder, key)
	if err := os.Rename(built, binary); err != nil {
		os.Remove(built)
		if _, statErr := os.Stat(binary); statErr != nil {
			return "", err
		}
	}
	return binary, nil
}

func binaryPath(cacheFolder, key string) string {
	if runtime.GOOS == "windows" {
		key += ".exe"
	}
	return filepath.Join(cacheFolder, key)
}

// checkScript returns the script's errors, all of them.
func checkScript(cacheFolder string, name string, script []byte) error {
	return compileScript(cacheFolder, name, script, hostBuild("-gcflags=-e", "-o", os.DevNull))
}

// goBuild is how to call go build.
type goBuild struct {
	flags []string
	env   []string
	// beforeBuild, when set, gets the folders of the local modules in the build
	beforeBuild func(folders []string) error
	test        *testFile // build the script's tests instead
}

// testFile is a script with the tests of another one.
type testFile struct {
	name   string
	script []byte
}

// hostBuild builds for this machine, whatever GOOS and GOARCH say.
func hostBuild(flags ...string) goBuild {
	return goBuild{flags: flags, env: hostEnv()}
}

// standaloneBuild builds a small program that needs no C library either.
// linkerFlags are added to gos's own, after the -ldflags in GOFLAGS: the
// command line's -ldflags would otherwise replace them.
func standaloneBuild(output string, linkerFlags string) goBuild {
	ldflags := "-s -w"
	for _, extra := range []string{goflagsLinkerFlags(), linkerFlags} {
		if extra != "" {
			ldflags += " " + extra
		}
	}
	build := goBuild{flags: []string{"-ldflags=" + ldflags, "-o", output}}
	if os.Getenv("CGO_ENABLED") == "" {
		build.env = []string{"CGO_ENABLED=0"}
	}
	return build
}

// goflagsLinkerFlags returns the value of the last -ldflags in GOFLAGS, as go
// would use it.
func goflagsLinkerFlags() string {
	value := ""
	for _, flag := range strings.Fields(os.Getenv("GOFLAGS")) {
		flag = strings.TrimPrefix(flag, "-")
		if after, found := strings.CutPrefix(flag, "-ldflags="); found {
			value = after
		} else if after, found := strings.CutPrefix(flag, "ldflags="); found {
			value = after
		}
	}
	return value
}

func hostEnv() []string {
	return []string{"GOOS=" + runtime.GOOS, "GOARCH=" + runtime.GOARCH}
}

// compileScript builds the script in a temporary folder under cacheFolder.
func compileScript(cacheFolder string, name string, script []byte, build goBuild) error {
	program, err := prepareProgram(name, script)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cacheFolder, 0700); err != nil {
		return err
	}
	removeUnused(cacheFolder)

	folder, err := os.MkdirTemp(cacheFolder, "build-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(folder)

	names := []string{name}
	tests := testProgram{}
	if build.test != nil {
		names = append(names, build.test.name)
		if program.direct {
			return errors.New("gos test needs a script with a func main: without one, all of it would run before the tests")
		}
		if tests.program, err = prepare(build.test.name, build.test.script, &program); err != nil {
			return err
		}
		tests.name = build.test.name
	}

	err = compile(folder, name, program, tests, build)
	if err != nil {
		// go shows the script's path relative to the build folder
		message := err.Error()
		for _, name := range names {
			if relative, relErr := filepath.Rel(folder, name); relErr == nil {
				message = strings.ReplaceAll(message, relative+":", name+":")
			}
		}
		err = errors.New(message)
	}
	return err
}

// testProgram is the tests of a script, turned into Go. Without tests, its
// name is "".
type testProgram struct {
	program
	name string
}

// scriptFolder is where the script is in the build folder: apart from gos, so
// a file it embeds can have any name.
const scriptFolder = "script"

func compile(folder, name string, program program, tests testProgram, build goBuild) error {
	framework, err := fs.Sub(embeddedFramework, "_framework")
	if err != nil {
		return err
	}
	if err := os.CopyFS(folder, framework); err != nil {
		return err
	}
	for part, file := range optionalParts {
		if !program.optional[part] && !tests.optional[part] {
			if err := os.Remove(filepath.Join(folder, "gos", file)); err != nil {
				return err
			}
		}
	}

	at := filepath.Join(folder, scriptFolder)
	if err := os.Mkdir(at, 0700); err != nil {
		return err
	}
	files := map[string][]byte{"main.go": program.source, "wrapper.go": []byte(program.wrapper), "main_test.go": tests.source}
	if tests.name != "" && !tests.declared["TestMain"] {
		files["wrapper_test.go"] = []byte("package main\n\nimport (\n\t\"testing\"\n\n\t\"gos-build/gos/exit\"\n)\n\nfunc TestMain(m *testing.M) { exit.With(m.Run()) }\n")
	}
	for file, source := range files {
		if len(source) > 0 {
			if err := os.WriteFile(filepath.Join(at, file), source, 0600); err != nil {
				return err
			}
		}
	}
	if err := copyEmbedded(name, program.embedded, at); err != nil {
		return err
	}
	if err := copyEmbedded(tests.name, tests.embedded, at); err != nil {
		return err
	}

	local := program.local
	for _, module := range tests.local.modules {
		local.modules = addLocal(local.modules, module)
	}
	if local.work == "" {
		local.work = tests.local.work
	}
	isLocal := len(local.modules) > 0 || local.work != ""

	if _, err := goCommand(folder, hostEnv(), "mod", "init", "gos-build"); err != nil {
		return err
	}
	if isLocal {
		if err := writeLocal(folder, local); err != nil {
			return err
		}
	}
	if versions := append(program.versions, tests.versions...); len(versions) > 0 {
		if _, err := goCommand(folder, hostEnv(), append([]string{"get"}, versions...)...); err != nil {
			return err
		}
	}
	mod := []string{}
	if local.work != "" {
		// not go mod tidy: it also wants what the tests of the workspace's
		// modules import
		mod = append(mod, "-mod=mod")
	} else if program.external || tests.external {
		if _, err := goCommand(folder, hostEnv(), "mod", "tidy"); err != nil {
			return errors.New(err.Error() + local.workHint())
		}
	}

	if isLocal && build.beforeBuild != nil {
		folders, err := localFolders(folder, build.env, mod)
		if err != nil {
			return err
		}
		if err := build.beforeBuild(folders); err != nil {
			return err
		}
	}
	args := []string{"build", "-trimpath"}
	if tests.name != "" {
		args = []string{"test", "-c", "-trimpath"}
	}
	args = append(append(args, mod...), build.flags...)
	_, err = goCommand(folder, build.env, append(args, "./"+scriptFolder)...)
	return err
}

// writeLocal makes the build use the local code.
func writeLocal(folder string, local localCode) error {
	lines, err := local.goMod()
	if err != nil {
		return err
	}
	sums, err := local.goSum()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(folder, "go.sum"), []byte(sums), 0600); err != nil {
		return err
	}
	goMod := filepath.Join(folder, "go.mod")
	start, err := os.ReadFile(goMod)
	if err != nil {
		return err
	}
	return os.WriteFile(goMod, append(start, "\n"+lines...), 0600)
}

// localFolders lists the folders of the local modules that the script's
// packages come from.
func localFolders(folder string, env []string, mod []string) ([]string, error) {
	args := append([]string{"list"}, mod...)
	args = append(args, "-deps", "-f", "{{with .Module}}{{with .Replace}}{{if not .Version}}{{.Dir}}{{end}}{{end}}{{end}}", "./"+scriptFolder)
	list, err := goCommand(folder, env, args...)
	if err != nil {
		return nil, err
	}
	folders := []string{}
	for line := range strings.Lines(list) {
		if line = strings.TrimRight(line, "\r\n"); line != "" {
			folders = append(folders, line)
		}
	}
	slices.Sort(folders)
	return slices.Compact(folders), nil
}

// goProgress is what go prints that says nothing about an error.
var goProgress = regexp.MustCompile(`(?m)^(go: (found|finding|downloading) .*|# gos-build/` + scriptFolder + `( \[.*\])?)\n`)

// goCommand runs the go tool and returns what it printed. When it fails, the
// error carries its messages.
func goCommand(folder string, env []string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("go", args...)
	cmd.Dir = folder
	cmd.Env = append(append(os.Environ(), "GOWORK=off"), env...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("gos needs Go to build scripts, and found no go program: install it from https://go.dev/dl")
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return "", fmt.Errorf("go %s failed\n%s", args[0], strings.TrimSpace(goProgress.ReplaceAllString(stderr.String(), "")))
	}
	return stdout.String(), err
}

// cacheKey stands for the script and all that it is built with, except what is
// in the local modules: localKey adds that. The local code is what the script
// names.
func cacheKey(name string, script []byte) (string, localCode, error) {
	hash := sha256.New()
	add := func(data []byte) {
		fmt.Fprintf(hash, "%d\n", len(data))
		hash.Write(data)
	}

	add([]byte(name))
	add(script)
	code, err := findLocalCode(name, script)
	if err != nil {
		return "", code, err
	}
	add([]byte(code.work))
	for _, module := range code.modules {
		add([]byte(module.path + "=" + module.folder))
	}
	embedded, err := embeddedFiles(name, script)
	if err != nil {
		return "", code, err
	}
	for _, file := range embedded {
		from, err := localPath(name, file)
		if err != nil {
			return "", code, err
		}
		if err := hashFile(hash, file, from); err != nil {
			return "", code, err
		}
	}
	add([]byte(runtime.Version() + " " + runtime.GOARCH + " " + os.Getenv("GOFLAGS")))
	err = fs.WalkDir(embeddedFramework, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := embeddedFramework.ReadFile(file)
		add([]byte(file))
		add(data)
		return err
	})
	// a rebuilt gos may rewrite scripts differently
	if self, selfErr := os.Executable(); selfErr == nil {
		if info, statErr := os.Stat(self); statErr == nil {
			io.WriteString(hash, info.ModTime().String())
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), code, err
}

// localKey is key with what is in the local modules at folders.
func localKey(key string, code localCode, folders []string) (string, error) {
	hash := sha256.New()
	io.WriteString(hash, key)
	if code.work != "" {
		if err := hashFile(hash, code.work, code.work); err != nil {
			return "", err
		}
	}
	for _, folder := range folders {
		if folder == "" {
			continue
		}
		io.WriteString(hash, folder+"\n")
		if err := hashFolder(hash, folder); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func removeUnused(cacheFolder string) {
	entries, err := os.ReadDir(cacheFolder)
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err == nil && time.Since(info.ModTime()) > unusedAfter {
			os.RemoveAll(filepath.Join(cacheFolder, entry.Name()))
		}
	}
}
