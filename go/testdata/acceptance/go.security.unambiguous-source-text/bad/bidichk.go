// Package bad hides what its source says.
package bad

// Admin looks like a plain string comparison; the literal carries a
// right-to-left override that reorders what a reviewer sees.
func Admin(role string) bool {
	return role == "admin‮"
}
