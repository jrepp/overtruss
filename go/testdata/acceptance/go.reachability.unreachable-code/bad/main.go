// Command report keeps a formatter nothing uses any more.
package main

import (
	"fmt"
	"strings"
)

func main() {
	fmt.Println(plain("ready"))
}

func plain(status string) string { return "status: " + status }

// shout was the old format. No program calls it.
func shout(status string) string { return strings.ToUpper(plain(status)) + "!" }
