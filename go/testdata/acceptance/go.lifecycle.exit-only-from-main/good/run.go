// Package run returns its failure to the caller.
package run

import "fmt"

// Check reports the failure; func main decides what exiting means.
func Check(err error) error {
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}
	return nil
}
