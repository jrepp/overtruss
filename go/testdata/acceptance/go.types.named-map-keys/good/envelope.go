// Package envelope names its keys: a struct for the known shape, a defined
// key type where the map is truly open.
package envelope

type result struct {
	OK       bool
	ExitCode int
}

// Key is the key type of an open envelope.
type Key string

// The keys an open envelope may carry.
const (
	KeyOK      Key = "ok"
	KeyPayload Key = "payload"
)

func build(ok bool) result { return result{OK: ok} }

func open(ok bool, extra map[string]int, name string) (map[Key]any, int) {
	return map[Key]any{KeyOK: ok}, extra[name]
}

var _, _ = build, open
