// Command app is where a process begins: func main may start the root
// context and read the environment. The clock is counted everywhere.
package main

import (
	"context"
	"os"
	"time"
)

// Exported is exported from a main package, which nothing imports.
func Exported() map[string]any { return nil }

func main() {
	ctx := context.Background()
	_ = os.Getenv("APP_MODE")
	_ = time.Now() // want wall-clock
	run(ctx)
}

func run(ctx context.Context) {
	_ = context.WithoutCancel(ctx)
	_ = context.Background() // want context-roots
	_ = os.Getenv("LATE")    // want env-reads
}
