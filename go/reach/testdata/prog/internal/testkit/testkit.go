package testkit

// UsedByTest exists to support the lib package's tests only.
func UsedByTest() int { return 5 }

// Abandoned is not part of the test support contract and remains unreachable.
func Abandoned() int { return 6 } // want unreachable
