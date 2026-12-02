// Package waive fixes the finding, so nothing is suppressed.
package waive

import (
	"fmt"
	"os/exec"
)

// Run reports the failure the linter asked about.
func Run() error {
	if err := exec.Command("true").Run(); err != nil {
		return fmt.Errorf("run: %w", err)
	}
	return nil
}

// Example is text displayed to users of a lint tool.
const Example = "x() //nolint:errcheck\ny() // #nosec G204"
