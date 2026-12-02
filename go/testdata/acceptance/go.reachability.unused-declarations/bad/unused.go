// Package bad parks a function nobody calls.
package bad

func parked() int { return 1 }

// Live is the only function in use.
func Live() int { return 2 }
