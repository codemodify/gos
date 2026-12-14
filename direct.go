package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// A script without a func main is written in the direct style: its code runs
// from top to bottom. All of it stays at package level, where Go initialises
// variables in the order they are written. That keeps every variable visible
// to the script's functions:
//
//	name := "x"       becomes  var name = "x"
//	fmt.Println(name) becomes  var _ = func() (gosStep int) { fmt.Println(name); return 0 }()
const (
	stepStart  = "var _ = func() (" + stepResult + " int) { "
	stepEnd    = "; return 0 }()"
	stepResult = "gosStep"
)

// hasMain reports whether the script declares func main.
func hasMain(src []byte) bool {
	for _, statement := range topLevelStatements(src) {
		if len(statement) > 2 && statement[0].tok == token.FUNC &&
			statement[1].text == "main" && statement[2].tok == token.LPAREN {
			return true
		}
	}
	return false
}

// topLevelStatements splits the script. Each statement ends with the
// semicolon after it.
func topLevelStatements(src []byte) [][]scriptToken {
	var statements [][]scriptToken
	tokens := scanTokens(src)
	depth, start := 0, 0
	for i, t := range tokens {
		switch t.tok {
		case token.LBRACK, token.LPAREN, token.LBRACE:
			depth++
		case token.RBRACK, token.RPAREN, token.RBRACE:
			depth--
		case token.SEMICOLON:
			if depth == 0 {
				if i > start {
					statements = append(statements, tokens[start:i+1])
				}
				start = i + 1
			}
		}
	}
	if start < len(tokens) { // an unclosed bracket: the parser reports it
		end := scriptToken{offset: len(src), tok: token.SEMICOLON, text: "\n"}
		statements = append(statements, append(tokens[start:len(tokens):len(tokens)], end))
	}
	return statements
}

// rewriteDirect turns a script in the direct style into declarations. The
// script's lines stay where they are.
func rewriteDirect(name string, src []byte) ([]byte, error) {
	var edits []edit
	declared := map[string]bool{}
	reused := 0

	stepEndsAt := -1 // where the open step ends, -1 without one
	closeStep := func() {
		if stepEndsAt != -1 {
			edits = append(edits, edit{stepEndsAt, stepEndsAt, stepEnd})
			stepEndsAt = -1
		}
	}

	for _, statement := range topLevelStatements(src) {
		first, end := statement[0].offset, statement[len(statement)-1].offset

		if isDeclaration(statement) {
			closeStep()
			for _, variable := range declaredVariables(src[first:end]) {
				declared[variable] = true
			}
			continue
		}

		names, define := definedNames(statement)
		if define == -1 {
			if stepEndsAt == -1 {
				edits = append(edits, edit{first, first, stepStart})
			}
			stepEndsAt = end
			continue
		}

		closeStep()
		edits = append(edits,
			edit{first, first, "var "},
			edit{statement[define].offset, statement[define].offset + 2, "="})

		// a, err := f() may assign to an err that exists already
		hasNew := false
		var assign strings.Builder
		for _, variable := range names {
			if !declared[variable.text] {
				hasNew = hasNew || variable.text != "_"
				declared[variable.text] = variable.text != "_"
				continue
			}
			reused++
			temporary := fmt.Sprintf("gosReused%d", reused)
			edits = append(edits, edit{variable.offset, variable.offset + len(variable.text), temporary})
			fmt.Fprintf(&assign, "; %s%s = %s%s", stepStart, variable.text, temporary, stepEnd)
		}
		if !hasNew {
			line := 1 + bytes.Count(src[:first], []byte("\n"))
			return nil, fmt.Errorf("%s:%d: no new variables on left side of :=, use = instead", name, line)
		}
		edits = append(edits, edit{end, end, assign.String()})
	}
	closeStep()
	return applyEdits(src, edits), nil
}

func isDeclaration(statement []scriptToken) bool {
	switch statement[0].tok {
	case token.PACKAGE, token.IMPORT, token.CONST, token.TYPE, token.VAR:
		return true
	case token.FUNC:
		if statement[1].tok == token.IDENT {
			return true
		}
		// func (t T) name() is a method, func(t T) { ... }(x) runs right away
		depth := 0
		for i, t := range statement {
			switch t.tok {
			case token.LPAREN:
				depth++
			case token.RPAREN:
				depth--
				if depth == 0 {
					return i+2 < len(statement) && statement[i+1].tok == token.IDENT && statement[i+2].tok == token.LPAREN
				}
			}
		}
	}
	return false
}

// declaredVariables lists the names in var a, b = ... and var ( ... ).
func declaredVariables(declaration []byte) []string {
	file, err := parser.ParseFile(token.NewFileSet(), "", "package p;"+string(declaration), 0)
	if err != nil {
		return nil // reported when the whole script is parsed
	}

	var names []string
	for _, decl := range file.Decls {
		if group, ok := decl.(*ast.GenDecl); ok && group.Tok == token.VAR {
			for _, spec := range group.Specs {
				for _, name := range spec.(*ast.ValueSpec).Names {
					names = append(names, name.Name)
				}
			}
		}
	}
	return names
}

// definedNames returns the a and b of a, b := ..., and the index of the :=.
// The index is -1 for any other statement.
func definedNames(statement []scriptToken) ([]scriptToken, int) {
	var names []scriptToken
	for i := 0; i+1 < len(statement); i += 2 {
		if statement[i].tok != token.IDENT {
			return nil, -1
		}
		names = append(names, statement[i])
		switch statement[i+1].tok {
		case token.DEFINE:
			return names, i + 1
		case token.COMMA:
		default:
			return nil, -1
		}
	}
	return nil, -1
}

// checkDirect rejects what would silently act on one step instead of the
// whole script.
func checkDirect(fset *token.FileSet, file *ast.File) error {
	var problem error
	report := func(node ast.Node, message string) {
		if problem == nil {
			problem = fmt.Errorf("%s: %s", fset.Position(node.Pos()), message)
		}
	}

	for _, decl := range file.Decls {
		step := stepBody(decl)
		if step == nil {
			continue
		}
		for _, statement := range step.List[:len(step.List)-1] { // without the return 0
			ast.Inspect(statement, func(node ast.Node) bool {
				switch node.(type) {
				case *ast.FuncLit:
					return false
				case *ast.ReturnStmt:
					report(node, "return only works inside a function, use os.Exit(0) to end the script")
				case *ast.DeferStmt:
					report(node, "defer only works inside a function")
				}
				return true
			})
		}
	}
	if problem == nil {
		problem = checkOrder(fset, file)
	}
	return problem
}

// checkOrder rejects code that uses a variable, maybe through a function,
// before the line that runs something to set it: Go would run that line first.
func checkOrder(fset *token.FileSet, file *ast.File) error {
	variables := map[*ast.Object]*ast.ValueSpec{}
	functions := map[*ast.Object]*ast.FuncDecl{}
	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			if decl.Name.Obj != nil {
				functions[decl.Name.Obj] = decl
			}
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				if spec, ok := spec.(*ast.ValueSpec); ok && decl.Tok == token.VAR && runsCode(spec) {
					for _, name := range spec.Names {
						variables[name.Obj] = spec
					}
				}
			}
		}
	}

	var problem error
	for _, decl := range file.Decls {
		if group, ok := decl.(*ast.GenDecl); !ok || group.Tok != token.VAR {
			continue
		}
		seen := map[*ast.Object]bool{}
		var visit func(node ast.Node, from token.Pos)
		visit = func(node ast.Node, from token.Pos) {
			ast.Inspect(node, func(node ast.Node) bool {
				ident, ok := node.(*ast.Ident)
				if !ok || ident.Obj == nil || problem != nil {
					return problem == nil
				}
				at := from
				if at == token.NoPos {
					at = ident.Pos()
				}
				if spec := variables[ident.Obj]; spec != nil && spec.Pos() > decl.End() {
					problem = fmt.Errorf("%s: this uses %s, which is only set on line %d",
						fset.Position(at), ident.Name, fset.Position(spec.Pos()).Line)
				}
				if function := functions[ident.Obj]; function != nil && !seen[ident.Obj] {
					seen[ident.Obj] = true
					visit(function, at)
				}
				return true
			})
		}
		visit(decl, token.NoPos)
	}
	return problem
}

// runsCode tells whether setting the variable does more than storing a value.
func runsCode(spec *ast.ValueSpec) bool {
	found := false
	for _, value := range spec.Values {
		ast.Inspect(value, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				found = true
			case *ast.UnaryExpr:
				found = found || node.Op == token.ARROW
			}
			return true
		})
	}
	return found
}

func stepBody(decl ast.Decl) *ast.BlockStmt {
	variable, ok := decl.(*ast.GenDecl)
	if !ok || variable.Tok != token.VAR || len(variable.Specs) != 1 {
		return nil
	}
	spec, ok := variable.Specs[0].(*ast.ValueSpec)
	if !ok || len(spec.Values) != 1 {
		return nil
	}
	call, ok := spec.Values[0].(*ast.CallExpr)
	if !ok {
		return nil
	}
	function, ok := call.Fun.(*ast.FuncLit)
	if !ok || function.Type.Results == nil || len(function.Type.Results.List) != 1 {
		return nil
	}
	names := function.Type.Results.List[0].Names
	if len(names) != 1 || names[0].Name != stepResult || len(function.Body.List) == 0 {
		return nil
	}
	return function.Body
}
