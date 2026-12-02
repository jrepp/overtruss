// Package run ends the process from below func main.
package run

import (
	"log"
	stdos "os"
)

// Must exits where a caller expected an error. The aliased import is still
// the os package.
func Must(err error) {
	if err != nil {
		log.Fatalf("run: %v", err)
	}
	stdos.Exit(0)
}
