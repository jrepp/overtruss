// Package assign gives each kind of identifier its own type.
package assign

// TaskID identifies a task.
type TaskID string

// SessionID identifies a session.
type SessionID string

// Claim records who holds a task.
type Claim struct {
	TaskID    TaskID
	SessionID SessionID
	Paid      string // ends in "id", names no identifier
}

// Assign no longer compiles with its arguments swapped.
func Assign(task TaskID, session SessionID) Claim {
	return Claim{TaskID: task, SessionID: session}
}
