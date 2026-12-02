// Package status returns a shape the compiler checks.
package status

// Result is the shape, named.
type Result struct {
	OK       bool `json:"ok"`
	ExitCode int  `json:"exit_code"`
}

// Report returns the typed result.
func Report(ok bool) Result {
	return Result{OK: ok}
}
