package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var embedLine = regexp.MustCompile(`(?m)^//go:embed[ \t]+(.*?)[ \t\r]*$`)

// embeddedFiles lists the files that a script's //go:embed lines name, relative
// to the script's folder. It may list more than go then embeds. A pattern that
// go doesn't accept, or that finds nothing, is left for go to report.
func embeddedFiles(name string, script []byte) ([]string, error) {
	lines := embedLine.FindAllSubmatch(script, -1)
	if len(lines) == 0 {
		return nil, nil
	}
	scriptFolder, err := localPath(name, ".")
	if err != nil {
		return nil, err
	}

	var files []string
	seen := map[string]bool{}
	add := func(file string) error {
		relative, err := filepath.Rel(scriptFolder, file)
		if err != nil || seen[relative] {
			return err
		}
		if filepath.Dir(relative) == "." && filepath.Ext(relative) == ".go" {
			return fmt.Errorf("%s: //go:embed can't take %s: put Go files in a folder and embed that", name, relative)
		}
		seen[relative] = true
		files = append(files, relative)
		return nil
	}
	for _, line := range lines {
		for _, pattern := range splitPatterns(string(line[1])) {
			pattern = filepath.FromSlash(strings.TrimPrefix(pattern, "all:"))
			if !filepath.IsLocal(pattern) {
				continue
			}
			matches, _ := filepath.Glob(filepath.Join(escapeGlob(scriptFolder), pattern))
			for _, match := range matches {
				err := filepath.WalkDir(match, func(file string, entry fs.DirEntry, err error) error {
					if err != nil || !entry.Type().IsRegular() {
						return err
					}
					return add(file)
				})
				if err != nil {
					return nil, err
				}
			}
		}
	}
	return files, nil
}

// escapeGlob makes a folder's name stand for itself in a pattern.
func escapeGlob(folder string) string {
	if os.PathSeparator == '\\' { // Windows has no such names, and no escapes
		return strings.ReplaceAll(folder, "[", "[[]")
	}
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(folder)
}

// splitPatterns splits what follows //go:embed on spaces. A pattern may be a
// Go string.
func splitPatterns(text string) []string {
	var patterns []string
	for text = strings.TrimSpace(text); text != ""; text = strings.TrimSpace(text) {
		if quoted, err := strconv.QuotedPrefix(text); err == nil {
			pattern, _ := strconv.Unquote(quoted)
			patterns = append(patterns, pattern)
			text = text[len(quoted):]
			continue
		}
		end := strings.IndexAny(text, " \t")
		if end == -1 {
			end = len(text)
		}
		patterns = append(patterns, text[:end])
		text = text[end:]
	}
	return patterns
}

// copyEmbedded puts the embedded files next to the program that is built.
func copyEmbedded(name string, files []string, target string) error {
	scriptFolder, err := localPath(name, ".")
	if err != nil {
		return err
	}
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(scriptFolder, file))
		if err != nil {
			return err
		}
		to := filepath.Join(target, file)
		if err := os.MkdirAll(filepath.Dir(to), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(to, data, 0600); err != nil {
			return err
		}
	}
	return nil
}
