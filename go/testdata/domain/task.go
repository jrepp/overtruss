// Package domain owns the task identity used in the re-export fixtures.
package domain

type TaskID string

func ParseTaskID(s string) TaskID { return TaskID(s) }
func (id TaskID) String() string  { return string(id) }
