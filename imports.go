package main

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	frameworkImport = "gos-build/gos"
	scriptMain      = "gosMain"
)

// program is a script turned into a Go file.
type program struct {
	source   []byte
	wrapper  string          // a second Go file, with the main that Go starts
	external bool            // it imports modules from outside the standard library
	versions []string        // the path@version of imports that ask for one
	local    localCode       // the modules it imports from folders on this machine
	embedded []string        // the files its //go:embed lines name
	optional map[string]bool // the parts of gos it uses that are only built in then
	declared map[string]bool // the names it declares at the top level
	direct   bool            // it runs from top to bottom, without a func main
}

// optionalParts are the parts of gos that make a program much bigger, and the
// files that add them.
var optionalParts = map[string]string{"HTTP": "http.go", "Archive": "archive.go"}

// prepareProgram turns a script into a complete Go file: it rewrites the gos
// syntax, and adds the package clause and the imports the script leaves out.
func prepareProgram(name string, script []byte) (program, error) {
	return prepare(name, script, nil)
}

// prepare is prepareProgram, also for the tests of a script: tested is the
// script then, and nil otherwise.
func prepare(name string, script []byte, tested *program) (program, error) {
	src := rewriteSyntax(script)

	direct := tested == nil && !hasMain(src)
	if direct {
		var err error
		if src, err = rewriteDirect(name, src); err != nil {
			return program{}, err
		}
	}

	header := "//line " + name + ":1\n"
	if tokens := scanTokens(src); len(tokens) == 0 || tokens[0].tok != token.PACKAGE {
		header = "package main\n" + header
	}
	src = append([]byte(header), src...)

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, 0)
	if err != nil {
		var all bytes.Buffer
		scanner.PrintError(&all, err)
		return program{}, errors.New(strings.TrimSpace(all.String()))
	}
	if direct {
		if err := checkDirect(fset, file); err != nil {
			return program{}, err
		}
	}
	offset := func(pos token.Pos) int { return fset.File(file.Pos()).Offset(pos) }

	result := program{direct: direct, optional: map[string]bool{}, declared: map[string]bool{}}
	for declared := range file.Scope.Objects {
		result.declared[declared] = true
	}
	used := usedPackages(file)
	if tested != nil {
		for declared := range tested.declared {
			delete(used, declared)
		}
	}
	for part := range optionalParts {
		result.optional[part] = slices.Contains(used["gos"], part)
	}
	if result.local.work, err = findWork(name, script); err != nil {
		return program{}, err
	}
	if result.embedded, err = embeddedFiles(name, script); err != nil {
		return program{}, err
	}
	importsEmbed := false
	var edits []edit
	for _, spec := range file.Imports {
		importPath, _ := strconv.Unquote(spec.Path.Value)
		if withoutVersion, version, ok := strings.Cut(importPath, "@"); ok {
			if isLocal(version) {
				module, err := findLocalModule(name, withoutVersion, version)
				if err != nil {
					return program{}, err
				}
				result.local.modules = addLocal(result.local.modules, module)
				result.external = true
			} else {
				result.versions = append(result.versions, importPath)
			}
			importPath = withoutVersion
			edits = append(edits, edit{offset(spec.Path.Pos()), offset(spec.Path.End()), strconv.Quote(importPath)})
		}
		if strings.Contains(strings.Split(importPath, "/")[0], ".") {
			result.external = true
		}
		importsEmbed = importsEmbed || importPath == "embed"
		if spec.Name != nil {
			delete(used, spec.Name.Name)
		} else {
			delete(used, guessPackageName(importPath))
		}
	}

	var imports []string
	_, usesGos := used["gos"]
	if usesGos {
		delete(used, "gos")
		imports = append(imports, frameworkImport)

		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "main" {
				edits = append(edits, edit{offset(fn.Name.Pos()), offset(fn.Name.End()), scriptMain})
			}
		}
	}
	if tested == nil {
		result.wrapper = mainWrapper(usesGos, direct)
	}
	if len(used) > 0 {
		std, err := findStandardImports(used)
		if err != nil {
			return program{}, err
		}
		imports = append(imports, std...)
	}

	// all on the package clause's line, so the script's lines keep their numbers
	var clause strings.Builder
	if embedLine.Match(script) && !importsEmbed && !slices.Contains(imports, "embed") {
		clause.WriteString("; import _ \"embed\"") // go asks for it
	}
	for _, importPath := range imports {
		fmt.Fprintf(&clause, "; import %q", importPath)
	}
	at := offset(file.Name.End())
	edits = append(edits, edit{at, at, clause.String()})

	result.source = applyEdits(src, edits)
	return result, nil
}

// mainWrapper returns the file with the main that Go starts, or "" when the
// script's own main is enough. With gos, it lets blocks started with
// gos.Flow.RunParallel finish before the script exits, and cleans up.
func mainWrapper(usesGos, direct bool) string {
	const imports = "package main\n\nimport (\n\t\"gos-build/gos/exit\"\n\t\"gos-build/gos/flow\"\n)\n\n"
	switch {
	case usesGos && direct:
		return imports + "func main() {\n\tdefer exit.Finish()\n\tflow.WaitAll()\n}\n"
	case usesGos:
		return imports + "func main() {\n\tdefer exit.Finish()\n\t" + scriptMain + "()\n\tflow.WaitAll()\n}\n"
	case direct:
		return "package main\n\nfunc main() {}\n"
	}
	return ""
}

// usedPackages lists each undeclared x used as x.Name, with those names.
func usedPackages(file *ast.File) map[string][]string {
	unresolved := map[*ast.Ident]bool{}
	for _, ident := range file.Unresolved {
		unresolved[ident] = true
	}

	used := map[string][]string{}
	ast.Inspect(file, func(node ast.Node) bool {
		if selector, ok := node.(*ast.SelectorExpr); ok {
			if ident, ok := selector.X.(*ast.Ident); ok && unresolved[ident] {
				used[ident.Name] = append(used[ident.Name], selector.Sel.Name)
			}
		}
		return true
	})
	return used
}

var majorVersion = regexp.MustCompile(`^v[0-9]+$`)

func guessPackageName(importPath string) string {
	base := path.Base(importPath)
	if majorVersion.MatchString(base) {
		base = path.Base(path.Dir(importPath))
	}
	base, _, _ = strings.Cut(base, ".") // gopkg.in/yaml.v3
	return strings.TrimPrefix(base, "go-")
}

// preferredImports settles names that several packages can serve.
var preferredImports = []string{"math/rand", "text/template"}

// findStandardImports returns the standard library import for each used
// package. A name it doesn't know is left for the compiler to report.
func findStandardImports(used map[string][]string) ([]string, error) {
	// not in the current folder: its go.mod has no say in this
	list, err := goCommand(os.TempDir(), hostEnv(), "list", "-find", "-f", "{{.Name}}\t{{.ImportPath}}\t{{.Dir}}", "std")
	if err != nil {
		return nil, err
	}

	dirs := map[string]string{}
	candidates := map[string][]string{}
	for line := range strings.Lines(list) {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) != 3 {
			continue
		}
		name, importPath, dir := fields[0], fields[1], fields[2]
		parts := strings.Split(importPath, "/")
		if _, ok := used[name]; !ok || parts[0] == "vendor" || slices.Contains(parts, "internal") {
			continue
		}
		dirs[importPath] = dir
		candidates[name] = append(candidates[name], importPath)
	}

	var imports []string
	for name, paths := range candidates {
		if len(paths) > 1 {
			paths = matchingPackages(paths, dirs, used[name])
		}
		best := paths[0]
		for _, preferred := range preferredImports {
			if slices.Contains(paths, preferred) {
				best = preferred
			}
		}
		// both have it, only one is safe for secrets
		if best == "math/rand" && slices.Contains(used[name], "Read") && slices.Contains(paths, "crypto/rand") {
			best = "crypto/rand"
		}
		imports = append(imports, best)
	}
	slices.Sort(imports)
	return imports, nil
}

// matchingPackages keeps the packages that declare every name, or all of them
// when none does.
func matchingPackages(paths []string, dirs map[string]string, names []string) []string {
	var matching []string
	for _, importPath := range paths {
		declared := declaredNames(dirs[importPath])
		if !slices.ContainsFunc(names, func(name string) bool { return !declared[name] }) {
			matching = append(matching, importPath)
		}
	}
	if len(matching) == 0 {
		return paths
	}
	return matching
}

func declaredNames(dir string) map[string]bool {
	names := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			continue
		}
		for name := range parsed.Scope.Objects {
			names[name] = true
		}
	}
	return names
}
