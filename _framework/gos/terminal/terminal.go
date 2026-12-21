package terminal

import (
	"fmt"
	"os"
)

type Terminal interface {
	Println(a ...any)
	Printf(format string, a ...any)
	// Eprintln is Println to stderr.
	Eprintln(a ...any)
}

type terminal struct{}

func NewTerminal() Terminal {
	return &terminal{}
}

func (thisRef *terminal) Println(a ...any) {
	os.Stdout.WriteString(fmt.Sprintln(a...))
}

func (thisRef *terminal) Printf(format string, a ...any) {
	os.Stdout.WriteString(fmt.Sprintf(format, a...))
}

func (thisRef *terminal) Eprintln(a ...any) {
	os.Stderr.WriteString(fmt.Sprintln(a...))
}
