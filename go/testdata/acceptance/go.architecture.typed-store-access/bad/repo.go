// Package repo asks a store whether it happens to do more.
package repo

type revoker interface{ Revoke() error }

// Revoke works only when the store has an optional method.
func Revoke(store any) error {
	if r, ok := store.(revoker); ok {
		return r.Revoke()
	}
	return nil
}
