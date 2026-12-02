// Package good names its errors and never returns nil, nil.
package good

import "errors"

// ErrNotFound reports a missing entry.
var ErrNotFound = errors.New("not found")

// ParseError reports the line that failed to parse.
type ParseError struct{ Line int }

func (ParseError) Error() string { return "parse error" }

// Entry is a lookup result.
type Entry struct{ Name string }

// Find returns the entry or ErrNotFound.
func Find(entries map[string]*Entry, name string) (*Entry, error) {
	if entry, ok := entries[name]; ok {
		return entry, nil
	}
	return nil, ErrNotFound
}
