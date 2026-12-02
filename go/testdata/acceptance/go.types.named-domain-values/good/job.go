// Package jobs describes a background job's progress.
package jobs

type Code string

type Phase string

const (
	Queued  Phase = "queued"
	Running Phase = "running"
)

type Job struct {
	TrussCode Code
	Phase     Phase
	Message   string
}
