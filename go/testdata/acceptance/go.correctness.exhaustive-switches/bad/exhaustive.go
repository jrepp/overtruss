// Package bad forgets a state.
package bad

// State is a task state.
type State int

// The task states.
const (
	Open State = iota
	Held
	Done
)

// Label names two of the three states.
func Label(s State) string {
	switch s {
	case Open:
		return "open"
	case Held:
		return "held"
	}
	return ""
}
