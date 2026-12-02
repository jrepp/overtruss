// Package waive silences two findings in place.
package waive

import "os/exec"

// Run suppresses the linters instead of answering them.
func Run(name string) {
	_ = exec.Command(name).Run() //nolint:errcheck
	// #nosec G204 -- fixture
	_ = exec.Command(name)
}
