// Package tasks re-exports the task ID "for convenience": importers now
// reach one name two ways, and this package answers for a type it does not
// own.
package tasks

import "github.com/jrepp/overtruss/go/testdata/domain"

// TaskID is domain.TaskID under a second name.
type TaskID = domain.TaskID

// ParseTaskID is domain.ParseTaskID under a second name.
var ParseTaskID = domain.ParseTaskID

// Title names a task for display.
func Title(id TaskID) string { return "task " + id.String() }
