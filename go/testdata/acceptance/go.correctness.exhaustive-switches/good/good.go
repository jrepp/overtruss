// Package good names every state.
package good

// State is a task state.
type State int

// The task states.
const (
	Open State = iota
	Held
	Done
)

// Label names each state.
func Label(s State) string {
	switch s {
	case Open:
		return "open"
	case Held:
		return "held"
	case Done:
		return "done"
	}
	return ""
}
