// Package repo calls a concrete method of a typed repository.
package repo

// Sessions is the typed repository for sessions.
type Sessions struct{ revoked bool }

// Revoke is a method every Sessions has.
func (s *Sessions) Revoke() error {
	s.revoked = true
	return nil
}

// Revoke revokes through the repository's own method.
func Revoke(sessions *Sessions) error {
	return sessions.Revoke()
}
