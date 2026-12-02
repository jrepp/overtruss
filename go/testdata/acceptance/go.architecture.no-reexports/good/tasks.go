// Package tasks speaks the domain's task ID; importers reach it through
// its owner.
package tasks

import "github.com/jrepp/overtruss/go/testdata/domain"

// Title names a task for display.
func Title(id domain.TaskID) string { return "task " + id.String() }
