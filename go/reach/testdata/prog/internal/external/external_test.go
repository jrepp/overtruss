package external_test

import (
	"testing"

	"github.com/jrepp/overtruss/go/reach/testdata/prog/internal/external"
)

func TestExternalPackageDoesNotReclassifyItsSubject(t *testing.T) {
	external.CalledByExternalTestOnly()
}
