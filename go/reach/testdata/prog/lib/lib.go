// Package lib is public API: other modules can import it.
package lib

// Shape is called through an interface.
type Shape interface {
	Area() int
	sealed()
}

// Square is the one Shape the program builds.
type Square struct{ Side int }

// Area is reached by a dynamic call, and by no test.
func (s Square) Area() int { return s.Side * s.Side } // want untested

func (Square) sealed() {}

// Twice is called by the program and by a test.
func Twice(n int) int { return double(n) }

func double(n int) int { return n * 2 }

// Max is generic and reached through an instance.
func Max[T int | string](a, b T) T { // want untested
	if a > b {
		return a
	}
	return b
}

// Offered is exported and nothing here calls it: its callers are in other
// repositories, so it is not dead, and what it calls is not dead either.
// No test reaches it.
func Offered() int { return helper() } // want untested

func helper() int { return 1 }

// OnlyTested is public API a test calls: not dead, and tested.
func OnlyTested() int { return 2 }

func abandoned() int { return 3 } // want unreachable

type private struct{}

// Public aliases make the receiver types nameable outside this package.
type Public = private

type pointerPrivate struct{}
type PublicPointer = *pointerPrivate

type genericPrivate[T any] struct{}
type PublicGeneric[T any] = genericPrivate[T]

// Exported is public through the alias even though its receiver's original
// declaration is private.
func (private) Exported() {} // want untested

func (pointerPrivate) PointerMethod() {} // want untested

func (genericPrivate[T]) GenericMethod() {} // want untested

type testAliasPrivate struct{}

func (testAliasPrivate) HiddenAliasMethod() {} // want unreachable
