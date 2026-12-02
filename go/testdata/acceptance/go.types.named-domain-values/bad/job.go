// Package jobs describes a background job's progress.
package jobs

type Label = string

type Job struct {
	TrussCode string
	Phase     Label
	Message   string
}
