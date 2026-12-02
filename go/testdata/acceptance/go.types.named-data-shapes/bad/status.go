// Package status returns a shape only its author can read.
package status

// Report returns keys the caller has to know by heart.
func Report(ok bool) map[string]any {
	return map[string]any{"ok": ok, "exit_code": 0}
}
