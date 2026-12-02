// Package scan counts banned shapes in Go source without type
// information: one parse per file, every check in the same pass.
//
// The counters are pure functions over a parsed file. Scan is the shell
// around them: it walks a tree, reads each file once, and remembers what it
// found per file content, so an unchanged file is never parsed twice.
//
// A check here cannot see types. It resolves a package-qualified name
// through the file's own imports, so an aliased import is still counted,
// but a local variable that shadows a package name is not told apart. Rules
// that need more than that belong in go/typed.
package scan
