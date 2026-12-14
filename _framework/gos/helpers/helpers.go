package helpers

import "fmt"

type Helpers struct {
	Strings Strings
}

type Strings struct{}

func (Strings) Format(format string, a ...any) string {
	return fmt.Sprintf(format, a...)
}
