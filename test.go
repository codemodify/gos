package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// testScript runs the tests of a script in the script's folder, and returns
// their exit code. The tests of tool.gos are in tool_test.gos next to it.
func testScript(cacheFolder, file string, flags []string) (int, error) {
	if file == "-" {
		return 1, errors.New("gos test needs the script's file")
	}
	name, script, err := readScript(file)
	if err != nil {
		return 1, err
	}
	extension := filepath.Ext(name)
	testName, testSource, err := readScript(strings.TrimSuffix(name, extension) + "_test" + extension)
	if err != nil {
		return 1, err
	}

	if err := os.MkdirAll(cacheFolder, 0700); err != nil {
		return 1, err
	}
	folder, err := os.MkdirTemp(cacheFolder, "test-*")
	if err != nil {
		return 1, err
	}
	defer os.RemoveAll(folder)

	binary := binaryPath(folder, "tests")
	build := hostBuild("-o", binary)
	build.test = &testFile{testName, testSource}
	if err := compileScript(cacheFolder, name, script, build); err != nil {
		return 1, err
	}
	if _, err := os.Stat(binary); err != nil {
		return 1, errors.New(testName + " has no tests")
	}

	cmd := exec.Command(binary, testFlags(flags)...)
	cmd.Dir = filepath.Dir(name)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return max(1, exitErr.ExitCode()), nil
	}
	return 0, err
}

// testFlags turns -run into the -test.run that a test program knows.
func testFlags(flags []string) []string {
	var result []string
	for i, flag := range flags {
		if flag == "-args" || flag == "--args" {
			return append(result, flags[i+1:]...)
		}
		if name := strings.TrimLeft(flag, "-"); name != flag && name != "" && !strings.HasPrefix(name, "test.") {
			flag = "-test." + name
		}
		result = append(result, flag)
	}
	return result
}
