// Command versioncheck validates a version against Go module conventions.
//
// Usage: versioncheck VERSION [LATEST]
//
// It reads the module path from go.mod and exits non-zero when the version is
// not a valid Go release tag, when a v2+ version lacks the /vN module-path
// suffix, or when it is not newer than LATEST.
package main

import (
	"fmt"
	"os"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/internal/semver"
)

// exitError is the status for a usage or validation failure, and maxArgs is
// the most arguments versioncheck accepts (VERSION plus an optional LATEST).
const (
	exitError = 2
	maxArgs   = 2
)

func main() {
	args := os.Args[1:]
	if len(args) < 1 || len(args) > maxArgs {
		fmt.Fprintln(os.Stderr, "usage: versioncheck VERSION [LATEST]")
		os.Exit(exitError)
	}
	version := args[0]
	latest := ""
	if len(args) == maxArgs {
		latest = args[1]
	}
	module := scan.ModulePath(".")
	if module == "" {
		fmt.Fprintln(os.Stderr, "versioncheck: no readable go.mod module path")
		os.Exit(exitError)
	}
	if err := semver.RefuseV2(version); err != nil {
		fmt.Fprintln(os.Stderr, "versioncheck:", err)
		os.Exit(exitError)
	}
	if err := semver.Validate(version, module, latest); err != nil {
		fmt.Fprintln(os.Stderr, "versioncheck:", err)
		os.Exit(exitError)
	}
}
