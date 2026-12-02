// Package good is plain ASCII with well-formed directives.
package good

//go:noinline
func slow() int { return 1 }

// Slow calls a function the compiler will not inline.
func Slow() int { return slow() }
