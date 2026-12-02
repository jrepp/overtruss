// Package api is handed what it needs; it imports nothing of the module.
package api

// Name returns the name it was given.
func Name(name func() string) string { return name() }
