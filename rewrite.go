package main

import (
	"bytes"
	"go/scanner"
	"go/token"
	"sort"
)

// edit replaces src[start:end] with text.
type edit struct {
	start, end int
	text       string
}

func applyEdits(src []byte, edits []edit) []byte {
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].start < edits[j].start })

	var out bytes.Buffer
	last := 0
	for _, e := range edits {
		out.Write(src[last:e.start])
		out.WriteString(e.text)
		last = e.end
	}
	out.Write(src[last:])
	return out.Bytes()
}

type scriptToken struct {
	offset int
	tok    token.Token
	text   string
}

// endsLine tells a semicolon Go adds at the end of a line from a written one.
func (t scriptToken) endsLine() bool {
	return t.tok == token.SEMICOLON && t.text == "\n"
}

func scanTokens(src []byte) []scriptToken {
	fset := token.NewFileSet()
	file := fset.AddFile("", -1, len(src))

	var s scanner.Scanner
	s.Init(file, src, func(token.Position, string) {}, 0) // the parser reports errors later

	var tokens []scriptToken
	for {
		pos, tok, text := s.Scan()
		if tok == token.EOF {
			return tokens
		}
		t := scriptToken{file.Offset(pos), tok, text}
		if t.endsLine() && len(tokens) > 0 { // before a comment, not after it
			t.offset = tokenEnd(src, tokens[len(tokens)-1])
		}
		tokens = append(tokens, t)
	}
}

func tokenEnd(src []byte, t scriptToken) int {
	switch {
	case t.tok == token.STRING && t.text[0] == '`':
		// the scanner drops carriage returns from its text
		if length := bytes.IndexByte(src[t.offset+1:], '`'); length != -1 {
			return t.offset + 1 + length + 1
		}
		return len(src)
	case t.text != "":
		return t.offset + len(t.text)
	}
	return t.offset + len(t.tok.String())
}

// bracket is an open (, [ or {.
type bracket struct {
	tok     token.Token
	literal bool // it opens a gos literal
}

// rewriteSyntax turns the gos syntax into Go:
//
//	{"a": 1}          into  map[string]any{"a": 1}
//	["a", "b"]        into  []string{"a", "b"}, see listType
//	(a int)=>{ ... }  into  func(a int){ ... }
//
// It works on tokens and only touches what isn't valid Go, so any Go program
// comes out as it went in. It never adds or removes a line: errors keep the
// script's line numbers.
func rewriteSyntax(src []byte) []byte {
	src = bytes.Clone(src)
	if bytes.HasPrefix(src, []byte("#!")) {
		copy(src, "//")
	}

	tokens := scanTokens(src)
	var edits []edit
	var open []bracket
	for i, t := range tokens {
		previous, inLiteral, inside := token.ILLEGAL, false, token.ILLEGAL
		if i > 0 {
			previous = tokens[i-1].tok
		}
		if len(open) > 0 {
			inside, inLiteral = open[len(open)-1].tok, open[len(open)-1].literal
		}

		switch t.tok {
		case token.LPAREN:
			open = append(open, bracket{t.tok, false})

		case token.LBRACE:
			literal := startsMap(previous, inside, inLiteral)
			if literal {
				edits = append(edits, edit{t.offset, t.offset, "map[string]any"})
			}
			open = append(open, bracket{t.tok, literal})

		case token.LBRACK:
			literal := false
			if startsList(previous, inLiteral) {
				if end := listEnd(tokens, i); end != -1 {
					literal = true
					edits = append(edits, edit{t.offset, t.offset + 1, listType(tokens[i+1:end]) + "{"})
				}
			}
			open = append(open, bracket{t.tok, literal})

		case token.RPAREN, token.RBRACK, token.RBRACE:
			if len(open) == 0 {
				return src // the parser reports it
			}
			open = open[:len(open)-1]
			if !inLiteral {
				continue
			}
			if tokens[i-1].endsLine() { // the last line may leave out its comma
				edits = append(edits, edit{tokens[i-1].offset, tokens[i-1].offset, ","})
			}
			if t.tok == token.RBRACK {
				edits = append(edits, edit{t.offset, t.offset + 1, "}"})
			}

		case token.ASSIGN:
			if params := arrowParams(tokens, i); params != -1 {
				edits = append(edits,
					edit{tokens[params].offset, tokens[params].offset, "func"},
					edit{t.offset, t.offset + 2, ""})
			}
		}
	}
	return applyEdits(src, edits)
}

// startsMap tells a gos {...} from Go's blocks and composite literals.
func startsMap(previous, inside token.Token, inLiteral bool) bool {
	switch previous {
	case token.ASSIGN, token.DEFINE, token.RETURN, token.LPAREN, token.ARROW:
		return true
	case token.COMMA:
		return inLiteral || inside == token.LPAREN
	case token.COLON, token.LBRACK:
		return inLiteral
	}
	return false
}

// startsList tells where a value can start, so a[0] is never a list.
func startsList(previous token.Token, inLiteral bool) bool {
	switch previous {
	case token.ASSIGN, token.DEFINE, token.RETURN, token.LPAREN, token.ARROW,
		token.COMMA, token.COLON, token.LBRACE, token.RANGE:
		return true
	case token.LBRACK:
		return inLiteral
	}
	return false
}

// listEnd returns the index of the ] closing the [ at tokens[open], or -1
// when that [ starts a Go type, as in []int{1} or [2]string{}.
func listEnd(tokens []scriptToken, open int) int {
	depth := 0
	hasComma := false
	for i := open; i < len(tokens); i++ {
		switch tokens[i].tok {
		case token.LBRACK, token.LPAREN, token.LBRACE:
			depth++
		case token.COMMA:
			hasComma = hasComma || depth == 1
		case token.RBRACK, token.RPAREN, token.RBRACE:
			depth--
			if depth > 0 {
				continue
			}
			if !hasComma && i+1 < len(tokens) && startsType(tokens[i+1].tok) {
				return -1
			}
			return i
		}
	}
	return -1
}

func startsType(tok token.Token) bool {
	switch tok {
	case token.IDENT, token.LBRACK, token.LPAREN, token.MUL, token.ARROW,
		token.MAP, token.CHAN, token.FUNC, token.STRUCT, token.INTERFACE:
		return true
	}
	return false
}

// listType returns the type of a list: []string, []int, []float64, []bool or
// a list of those when every item is written as one, otherwise []any.
func listType(items []scriptToken) string {
	result := ""
	add := func(item []scriptToken) {
		kind := itemType(item)
		switch {
		case result == "" || result == kind:
			result = kind
		case result == "int" && kind == "float64", result == "float64" && kind == "int":
			result = "float64"
		default:
			result = "any"
		}
	}

	depth, start := 0, 0
	for i, t := range items {
		switch t.tok {
		case token.LBRACK, token.LPAREN, token.LBRACE:
			depth++
		case token.RBRACK, token.RPAREN, token.RBRACE:
			depth--
		case token.COMMA:
			if depth == 0 {
				add(items[start:i])
				start = i + 1
			}
		}
	}
	last := items[start:]
	if len(last) > 0 && last[len(last)-1].endsLine() {
		last = last[:len(last)-1]
	}
	if len(last) > 0 {
		add(last)
	}

	if result == "" {
		result = "any"
	}
	return "[]" + result
}

func itemType(item []scriptToken) string {
	if len(item) == 0 {
		return "any"
	}
	if item[0].tok == token.LBRACK && listEnd(item, 0) == len(item)-1 {
		return listType(item[1 : len(item)-1])
	}
	if item[0].tok == token.SUB && len(item) == 2 && item[1].tok != token.STRING {
		item = item[1:]
	}
	if len(item) != 1 {
		return "any"
	}
	switch item[0].tok {
	case token.STRING:
		return "string"
	case token.INT:
		return "int"
	case token.FLOAT:
		return "float64"
	case token.IDENT:
		if item[0].text == "true" || item[0].text == "false" {
			return "bool"
		}
	}
	return "any"
}

// arrowParams returns the index of the ( that starts the function whose => is
// at tokens[arrow], or -1 when there is none. A result may follow the
// parameters: (a int) string =>{ ... }, (a int) (string, error) =>{ ... }.
func arrowParams(tokens []scriptToken, arrow int) int {
	if arrow+2 >= len(tokens) || tokens[arrow+1].tok != token.GTR ||
		tokens[arrow+1].offset != tokens[arrow].offset+1 || tokens[arrow+2].tok != token.LBRACE {
		return -1
	}

	i := arrow - 1
	for i >= 0 {
		switch tokens[i].tok {
		case token.IDENT, token.PERIOD, token.MUL, token.LBRACK, token.RBRACK, token.MAP, token.INT:
			i--
			continue
		}
		break
	}

	params := openingParen(tokens, i)
	if params > 0 && tokens[params-1].tok == token.RPAREN { // that was the result
		params = openingParen(tokens, params-1)
	}
	return params
}

func openingParen(tokens []scriptToken, closing int) int {
	depth := 0
	for i := closing; i >= 0; i-- {
		switch tokens[i].tok {
		case token.RPAREN:
			depth++
		case token.LPAREN:
			depth--
		}
		if depth == 0 {
			if tokens[i].tok == token.LPAREN {
				return i
			}
			return -1
		}
	}
	return -1
}
