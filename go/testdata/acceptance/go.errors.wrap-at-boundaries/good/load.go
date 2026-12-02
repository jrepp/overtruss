// Package load says what it was doing when a dependency failed.
package load

import (
	"fmt"
	"os"
)

// Config wraps at the boundary, once.
func Config(path string) ([]byte, error) {
	data, err := read(path)
	if err != nil {
		return nil, fmt.Errorf("load config %s: %w", path, err)
	}
	return data, nil
}

// read is internal: its bare error never leaves the package unwrapped.
func read(path string) ([]byte, error) {
	return os.ReadFile(path)
}
