// Package kithelpers is the encapsulation checks' test input: a grab-bag
// name, and names re-exported from another package of the module.
package kithelpers // want package-contract

import (
	"time"

	"github.com/jrepp/overtruss/go/testdata/domain"
)

// TaskID is another package's type under a second name.
type TaskID = domain.TaskID // want re-export

// ParseTaskID is another package's function under a second name.
var ParseTaskID = domain.ParseTaskID // want re-export

// parse is unexported: no importer reaches it.
var parse = domain.ParseTaskID

type own struct{}

// Own is this package's own type under a second name.
type Own = own

// Wait is a value chosen from a library, not a second path to it.
const Wait = time.Second

// Use keeps the unexported names used.
func Use() (any, Own) { return parse, Own{} }
