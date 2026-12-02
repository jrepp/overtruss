// Package shapes is the typed checks' test input. A line a check must
// report ends in a comment naming the check; every other line must be
// left alone.
package shapes

import (
	stdctx "context"
	"errors"
	"fmt"
	"os"
	wall "time"

	"gopkg.in/yaml.v3"
)

type clock struct{}

func (clock) Now() wall.Time { return wall.Time{} }

type env struct{}

func (env) Getenv(string) string { return "" }

// Aliased imports are still the packages they name.
func aliased() {
//line synthetic.go:900
	_ = wall.Now()              // want wall-clock
	_ = wall.Since(wall.Time{}) // want wall-clock
	_ = wall.Until(wall.Time{}) // want wall-clock
	_ = wall.Unix(0, 0)         // builds a value, reads nothing
	_ = stdctx.Background()     // want context-roots
	_ = stdctx.TODO()           // want context-roots
	_, _ = os.LookupEnv("X")    // want env-reads
	_ = os.Environ()            // want env-reads
}

// A local value named like a package is not the package.
func shadowed(time clock, os env, context env) {
	_ = time.Now()
	_ = os.Getenv("X")
	_ = context.Getenv("X")
}

// Load returns a foreign error as it got it.
func Load(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err // want error-boundary
	}
	return data, nil
}

// Remove delegates and adds nothing.
func Remove(path string) error {
	return os.Remove(path) // want error-boundary
}

// Wrapped says what it was doing.
func Wrapped(path string) error {
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

// Reassigned held a foreign error, then replaced it with its own.
func Reassigned(path string) error {
	err := os.Remove(path)
	if err != nil {
		err = errors.New("could not remove")
	}
	return err
}

// Local returns the error of a function in this package: the boundary is
// where the package ends, not where a function does.
func Local(path string) error {
	return inner(path)
}

func inner(path string) error {
	return os.Remove(path) // unexported: not a boundary
}

// Node hands out the YAML library's type.
func Node() *yaml.Node { return nil } // want api-leak

// Holder shows a dependency in a field and hides one in another.
type Holder struct {
	Public  []yaml.Node // want api-leak
	private yaml.Node
}

// Wrap takes its own type; what Holder holds privately is not API.
func Wrap(h Holder) Holder { return Holder{private: h.private} }

// Payload passes a shape nobody declared.
func Payload() map[string]any { return nil } // want untyped-shape

// Rows nests the same shape.
var Rows []map[string]interface{} // want untyped-shape

// Counts is a map with a known value type: a real map.
func Counts() map[string]int { return nil }

// TaskID is a defined identifier type: the fix, not a finding.
type TaskID string

// Lease mixes typed and bare identifiers.
type Lease struct {
	Task    TaskID
	OwnerID string // want bare-id
	Shards  []int
	NodeIDs []int64 // want bare-id
	Valid   bool
	ownerID string
}

// Renew takes one bare identifier and one typed.
func Renew(
	leaseID string, // want bare-id
	task TaskID,
	attempt int,
) {
}

// Owner returns a bare identifier by name.
func (Lease) Owner() (
	ownerID string, // want bare-id
) {
	return ""
}

func renew(leaseID string) { _ = Lease{ownerID: leaseID} }

var _ = renew

type key string

const keyOK key = "ok"

type header map[string][]string

func maps(open map[string]int, typed map[key]any, name string, h header) {
	_ = map[string]any{"ok": true, "n": 1} // want literal-keys
	_ = open["known"]                      // want literal-keys
	_ = h["Accept"]                        // want literal-keys
	_ = open[name]
	_ = typed[keyOK]
	_ = map[key]any{keyOK: true}
	_ = map[string]int{name: 1}
	var node yaml.Node
	_ = node.Content
}

func lookup(name string) any { return name }

func generic[T any](v T) T { return v }

func roundTrips(v any, other any) {
	_ = lookup("a").(string) // want any-round-trip
	_, _ = other.(string)
	_ = generic(1)
	switch v.(type) { // want any-round-trip
	case int:
	}
	local := other
	switch local.(type) {
	case int:
	}
}

var _, _ = maps, roundTrips

// Msg is a named empty interface, as a framework declares one.
type Msg any

func update(msg Msg) {
	switch msg.(type) {
	case int:
	}
}

var _ = update
