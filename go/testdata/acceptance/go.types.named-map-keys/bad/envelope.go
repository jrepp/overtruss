// Package envelope addresses a map by keys only its author knows.
package envelope

func build(ok bool) map[string]any {
	return map[string]any{"ok": ok, "exit_code": 0}
}

func exitCode(envelope map[string]any) any {
	return envelope["exit_code"]
}

var _, _ = build, exitCode
