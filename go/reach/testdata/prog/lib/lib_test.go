package lib

import "testing"

import "github.com/jrepp/overtruss/go/reach/testdata/prog/internal/testkit"

type TestOnlyAlias = testAliasPrivate

func TestLib(t *testing.T) {
	if OnlyTested() != 2 || Twice(2) != 4 || testkit.UsedByTest() != 5 {
		t.Fatal("lib")
	}
}

// Helper is exported from a test file: test code, not API.
func Helper() {}
