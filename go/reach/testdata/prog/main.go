// Command prog is the reachability test's program.
package main

import (
	"fmt"

	"github.com/jrepp/overtruss/go/reach/testdata/prog/hidden"
	"github.com/jrepp/overtruss/go/reach/testdata/prog/lib"
)

func main() {
	var s lib.Shape = lib.Square{Side: 2}
	fmt.Println(s.Area(), lib.Twice(3), lib.Max(1, 2), hidden.Used())
}

func orphan() {} // want unreachable
