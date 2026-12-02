// Package bad swallows the errors it sees.
package bad

import "os"

// Load sees the error and reports success.
func Load(name string) ([]byte, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, nil
	}
	return data, nil
}
