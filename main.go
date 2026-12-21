package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
)

const usage = `Usage: gos <script> [arguments]            run a script
   or: cat script.gos | gos               run a script from stdin
   or: gos - [arguments]                  the same, with arguments
   or: gos build <script> [output]        make a program that runs without gos and Go
   or: gos check <script>                 show the script's errors without running it
   or: gos test <script> [flags]          run the tests in <script>_test.gos, with the flags of go test
   or: gos version                        show the version of gos`

// version is set by release.gos.
var version string

func main() {
	userCache, err := os.UserCacheDir()
	if err != nil {
		fail(err)
	}
	cacheFolder := filepath.Join(userCache, "gos")

	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "build":
			if len(args) < 2 || len(args) > 3 {
				failUsage()
			}
			output, err := buildStandalone(cacheFolder, args[1], strings.Join(args[2:], ""))
			if err != nil {
				fail(err)
			}
			fmt.Println(output)
			return
		case "test":
			if len(args) < 2 {
				failUsage()
			}
			exitCode, err := testScript(cacheFolder, args[1], args[2:])
			if err != nil {
				fail(err)
			}
			os.Exit(exitCode)
		case "version":
			if len(args) != 1 {
				failUsage()
			}
			fmt.Println(gosVersion())
			return
		case "check":
			if len(args) != 2 {
				failUsage()
			}
			name, script, err := readScript(args[1])
			if err == nil {
				err = checkScript(cacheFolder, name, script)
			}
			if err != nil {
				fail(err)
			}
			return
		}
	}

	if len(args) == 0 {
		if !isPiped(os.Stdin) {
			failUsage()
		}
		args = []string{"-"}
	}
	name, script, err := readScript(args[0])
	if err != nil {
		fail(err)
	}
	binary, err := buildScript(cacheFolder, name, script)
	if err != nil {
		fail(err)
	}

	// the script sees its own name as os.Args[0], then its arguments
	exitCode, err := runBinary(binary, args)
	if err != nil {
		fail(err)
	}
	os.Exit(exitCode)
}

// gosVersion is the release, or what go install knows about the source.
func gosVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return "unknown"
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "err: %s\n", err)
	os.Exit(1)
}

func failUsage() {
	fmt.Fprintln(os.Stderr, usage)
	os.Exit(1)
}

// readScript returns the script and the name errors show for it. The file -
// is stdin.
func readScript(file string) (string, []byte, error) {
	if file == "-" {
		script, err := io.ReadAll(os.Stdin)
		return "stdin.gos", script, err
	}

	absFile, err := filepath.Abs(file)
	if err != nil {
		return "", nil, err
	}
	script, err := os.ReadFile(absFile)
	return absFile, script, err
}

func isPiped(file *os.File) bool {
	stat, err := file.Stat()
	return err == nil && stat.Mode()&os.ModeCharDevice == 0
}

// buildStandalone builds the script into output, by default the script's name
// without its extension, in the current folder. GOOS and GOARCH choose another
// system.
func buildStandalone(cacheFolder, file, output string) (string, error) {
	name, script, err := readScript(file)
	if err != nil {
		return "", err
	}

	if output == "" {
		output = strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
		if targetSystem() == "windows" {
			output += ".exe"
		}
	}
	if output, err = filepath.Abs(output); err != nil {
		return "", err
	}
	if output == name {
		return "", errors.New("the program would replace the script, give it another name: gos build <script> <output>")
	}
	return output, compileScript(cacheFolder, name, script, standaloneBuild(output))
}

func targetSystem() string {
	if system := os.Getenv("GOOS"); system != "" {
		return system
	}
	return runtime.GOOS
}
