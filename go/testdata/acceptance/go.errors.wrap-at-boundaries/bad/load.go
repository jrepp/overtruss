// Package load hands its caller another package's error as it got it.
package load

import "os"

// Config returns os.ReadFile's error with no word about what was loading.
func Config(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Remove delegates and adds nothing.
func Remove(path string) error {
	return os.Remove(path)
}
