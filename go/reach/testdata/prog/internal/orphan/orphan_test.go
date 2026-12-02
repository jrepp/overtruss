package orphan

import "testing"

func TestOnlyPackageOwnTests(t *testing.T) {
	CalledByOwnTestOnly()
}
