// Package config reads the environment far from the composition root.
package config

import "os"

// Mode reads a variable every time it is asked.
func Mode() string {
	if v, ok := os.LookupEnv("APP_MODE"); ok {
		return v
	}
	return os.Getenv("APP_DEFAULT_MODE")
}
