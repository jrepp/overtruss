// Package bad does not compile.
package bad

// Broken refers to a name nothing declares.
func Broken() int {
	return undeclared
}
