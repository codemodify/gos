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
	"runtime"
	"strings"
	"time"
)

//go:embed _framework
var embeddedFramework embed.FS

// unusedAfter is how long a built script stays cached without being run.
const unusedAfter = 30 * 24 * time.Hour

// buildScript returns the script's binary, building it only when the script,
// its path, a local module it imports or gos itself changed since the last run.
func buildScript(cacheFolder string, name string, script []byte) (string, error) {
	key, err := cacheKey(name, script)
	if err != nil {
		return "", err
	}
	binary := filepath.Join(cacheFolder, key)
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}

	if _, err := os.Stat(binary); err == nil {
		now := time.Now()
		os.Chtimes(binary, now, now) // keeps it from removeUnused
		return binary, nil
	}

	// built next to its final place, then renamed: a script started twice at
	// once never sees half a binary
	built := fmt.Sprintf("%s.%d", binary, os.Getpid())
	if err := compileScript(cacheFolder, name, script, hostBuild("-o", built)); err != nil {
		return "", err
	}
	if err := os.Rename(built, binary); err != nil {
		os.Remove(built)
		if _, statErr := os.Stat(binary); statErr != nil {
			return "", err
		}
	}
	return binary, nil
}

// checkScript returns the script's errors, all of them.
func checkScript(cacheFolder string, name string, script []byte) error {
	return compileScript(cacheFolder, name, script, hostBuild("-gcflags=-e", "-o", os.DevNull))
}

// goBuild is how to call go build.
type goBuild struct {
	flags []string
	env   []string
}

// hostBuild builds for this machine, whatever GOOS and GOARCH say.
func hostBuild(flags ...string) goBuild {
	return goBuild{flags, hostEnv()}
}

// standaloneBuild builds a small program that needs no C library either.
func standaloneBuild(output string) goBuild {
	build := goBuild{flags: []string{"-ldflags=-s -w", "-o", output}}
	if os.Getenv("CGO_ENABLED") == "" {
		build.env = []string{"CGO_ENABLED=0"}
	}
	return build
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

	err = compile(folder, program, build)
	if err != nil {
		// go shows the script's path relative to the build folder
		if relative, relErr := filepath.Rel(folder, name); relErr == nil {
			err = errors.New(strings.ReplaceAll(err.Error(), relative+":", name+":"))
		}
	}
	return err
}

func compile(folder string, program program, build goBuild) error {
	framework, err := fs.Sub(embeddedFramework, "_framework")
	if err != nil {
		return err
	}
	if err := os.CopyFS(folder, framework); err != nil {
		return err
	}
	if !program.usesHTTP {
		if err := os.Remove(filepath.Join(folder, "gos", "http.go")); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "main.go"), program.source, 0600); err != nil {
		return err
	}
	if program.wrapper != "" {
		if err := os.WriteFile(filepath.Join(folder, "wrapper.go"), []byte(program.wrapper), 0600); err != nil {
			return err
		}
	}

	if _, err := goCommand(folder, hostEnv(), "mod", "init", "gos-build"); err != nil {
		return err
	}
	for _, module := range program.locals {
		if _, err := goCommand(folder, hostEnv(), "mod", "edit", "-require="+module.path+"@v0.0.0", "-replace="+module.path+"="+module.folder); err != nil {
			return err
		}
	}
	if len(program.versions) > 0 {
		if _, err := goCommand(folder, hostEnv(), append([]string{"get"}, program.versions...)...); err != nil {
			return err
		}
	}
	if program.external {
		if _, err := goCommand(folder, hostEnv(), "mod", "tidy"); err != nil {
			return err
		}
	}
	args := append([]string{"build", "-trimpath"}, build.flags...)
	_, err = goCommand(folder, build.env, append(args, ".")...)
	return err
}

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
		message := strings.TrimPrefix(stderr.String(), "# gos-build\n")
		return "", fmt.Errorf("go %s failed\n%s", args[0], strings.TrimSpace(message))
	}
	return stdout.String(), err
}

func cacheKey(name string, script []byte) (string, error) {
	hash := sha256.New()
	add := func(data []byte) {
		fmt.Fprintf(hash, "%d\n", len(data))
		hash.Write(data)
	}

	add([]byte(name))
	add(script)
	locals, localErr := localImports(name, script)
	if localErr != nil {
		return "", localErr
	}
	for _, module := range locals {
		add([]byte(module.path + "=" + module.folder))
		if err := hashFolder(hash, module.folder); err != nil {
			return "", err
		}
	}
	add([]byte(runtime.Version() + " " + runtime.GOARCH + " " + os.Getenv("GOFLAGS")))
	err := fs.WalkDir(embeddedFramework, ".", func(file string, entry fs.DirEntry, err error) error {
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
	return fmt.Sprintf("%x", hash.Sum(nil)), err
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
