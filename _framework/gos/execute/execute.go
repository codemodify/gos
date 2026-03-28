package execute

import (
	"bytes"
	"os/exec"
	"strings"
)

type Execute interface {
	Run(cmdWithArgs string) string
}

type execute struct{}

func NewExecute() Execute {
	return &execute{}
}

func (thisRef *execute) Run(cmdWithArgs string) string {
	cmdWithArgsDetails := strings.Split(cmdWithArgs, " ")
	cmdNoArgs := cmdWithArgsDetails[0]
	cmdArgs := cmdWithArgsDetails[1:]

	cmdBinaryPath, err := exec.LookPath(cmdNoArgs)
	if err != nil {
		return err.Error()
	}

	var stdOutErr bytes.Buffer

	cmd := exec.Command(cmdBinaryPath, cmdArgs...)
	cmd.Stdout = &stdOutErr
	cmd.Stderr = &stdOutErr

	err = cmd.Run()
	if err != nil {
		return err.Error()
	}

	return stdOutErr.String()
}
