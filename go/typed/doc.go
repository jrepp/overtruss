// Package typed runs checks that need to know what a name refers to:
// which function a call reaches, where an error value came from.
//
// Load type-checks the packages of a module once, from source, against the
// export data the go command already built for their dependencies. Every
// check then reads the same typed syntax, so adding a check costs a walk,
// not another type-check.
//
// The checks are pure functions of a typed package. Load is the shell: it
// runs the go command and reads files.
package typed
