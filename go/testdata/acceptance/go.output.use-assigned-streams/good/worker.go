package worker

import (
	"fmt"
	"io"
	"os/exec"
)

func start(cmd *exec.Cmd, screen, diagnostics io.Writer) {
	cmd.Stdout, cmd.Stderr = screen, diagnostics
	fmt.Fprintln(diagnostics, "onboarding failed")
}
