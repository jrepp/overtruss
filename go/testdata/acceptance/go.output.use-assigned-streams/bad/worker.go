package worker

import (
	"fmt"
	"io"
	"os"
	"os/exec"
)

func start(cmd *exec.Cmd, screen, diagnostics io.Writer) {
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	fmt.Println("onboarding failed")
}
