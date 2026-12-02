package main

import (
	"testing"

	"github.com/jrepp/overtruss/go/testdata/acceptance/go.reachability.unreachable-code/good/internal/testkit"
)

func TestTestSupport(t *testing.T) {
	testkit.CalledByTest()
}
