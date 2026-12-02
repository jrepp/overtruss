// Command good reads the environment once, in func main, and passes it down.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Println(mode(os.Getenv("APP_MODE")))
}

func mode(configured string) string {
	if configured == "" {
		return "default"
	}
	return configured
}
