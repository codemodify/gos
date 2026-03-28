package main

import (
	"embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

//go:embed _framework
var embeddedFramework embed.FS

func main() {
	tempFolder, err := os.MkdirTemp("", "gos_temp_build_*")
	if err != nil {
		panic(err)
	}
	// fmt.Println("TEMP: ", tempFolder)
	// FIXME:
	defer os.RemoveAll(tempFolder)

	err = copyTree(embeddedFramework, "_framework", tempFolder)
	if err != nil {
		panic(err)
	}

	if len(os.Args) >= 2 && os.Args[1] != "-" {
		err = runFile(tempFolder, os.Args[1], os.Args[1:]...)
	} else if shouldReadFromStdin(os.Args) {
		err = runStdin(tempFolder, os.Args[1:]...)
	} else {
		println("Usage: gos <file>")
		println("   or: cat script.gos | gos")
		println("   or: gos -")
		os.Exit(1)
	}

	if err != nil {
		fmt.Printf("err: %s\n", err.Error())
		os.Exit(1)
	}
}

func runFile(tempFolder string, file string, args ...string) error {
	absFile, err := filepath.Abs(file)
	if err != nil {
		return err
	}

	data, err := os.ReadFile(absFile)
	if err != nil {
		return err
	}

	return runContent(tempFolder, data, args)
}

func runStdin(tempFolder string, args ...string) error {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}

	return runContent(tempFolder, data, args)
}

func runContent(tempFolder string, data []byte, args []string) error {
	err := os.Chdir(tempFolder)
	if err != nil {
		panic(err)
	}

	tempFile := "main.go"

	err = saveToFile(tempFile, data)
	if err != nil {
		return err
	}

	tempFileContent := string(data)

	tempFileContent = strings.ReplaceAll(tempFileContent, "#!/usr/bin/env gos", "")

	// dictionaries
	tempFileContent = strings.ReplaceAll(tempFileContent, " = {", " = map[string]any{")

	// arrays
	fromIndex := 0
	for {
		fromIndex = strings_IndexFromIndex(tempFileContent, " = [", fromIndex)
		if fromIndex == -1 {
			break
		}

		tempFileContent = replaceOnceFromIndex(tempFileContent, fromIndex, " = [", " = []any[")

		tempFileContent, fromIndex = replaceOnceOpenAndClosingTokens(tempFileContent, fromIndex+8, '[', ']', '{', '}')
	}

	tempFileContent = strings.ReplaceAll(tempFileContent, "(()=>{", "(func(){")

	// helpers
	tempFileContent = strings.ReplaceAll(tempFileContent, "gos.Helpers.Strings.Format", "fmt.Sprintf")

	// save
	err = saveToFile(tempFile, []byte(tempFileContent))
	if err != nil {
		return err
	}

	err = inserIntoFile(tempFile, "package main")
	if err != nil {
		return err
	}

	err = run(true, "go", "mod", "init", "gos-build")
	if err != nil {
		return err
	}

	err = run(true, "go", "mod", "tidy")
	if err != nil {
		return err
	}

	err = run(true, "goimports", "-w", tempFile)
	if err != nil {
		return err
	}

	err = run(true, "gofmt", "-w", tempFile)
	if err != nil {
		return err
	}

	argsUpdated := append([]string{"run", "."}, args[:]...)
	err = run(false, "go", argsUpdated[:]...)
	if err != nil {
		return err
	}

	return nil
}

func shouldReadFromStdin(args []string) bool {
	stat, err := os.Stdin.Stat()
	if err != nil {
		return false
	}

	return shouldReadFromStdinMode(args, stat.Mode())
}

func shouldReadFromStdinMode(args []string, stdinMode os.FileMode) bool {
	if len(args) >= 2 && args[1] == "-" {
		return true
	}

	if len(args) >= 2 {
		return false
	}

	return stdinMode&os.ModeCharDevice == 0
}
