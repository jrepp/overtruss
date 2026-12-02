package bad

import "os"

// Both checks the second error and returns the first, which is nil.
func Both(a, b string) error {
	_, err := os.Stat(a)
	if err != nil {
		return err
	}
	_, err2 := os.Stat(b)
	if err2 != nil {
		return err
	}
	return nil
}
