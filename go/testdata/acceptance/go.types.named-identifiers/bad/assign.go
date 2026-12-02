// Package assign takes two identifiers the compiler cannot tell apart.
package assign

// Claim records who holds a task. Both fields are bare strings.
type Claim struct {
	TaskID    string
	SessionID string
}

// Assign compiles just as well with its arguments swapped.
func Assign(taskID, sessionID string) Claim {
	return Claim{TaskID: taskID, SessionID: sessionID}
}
