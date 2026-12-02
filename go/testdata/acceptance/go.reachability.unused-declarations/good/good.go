// Package good has no parked code.
package good

func helper() int { return 1 }

// Live uses its helper.
func Live() int { return helper() + 1 }
