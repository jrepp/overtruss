// Command report holds only what it runs.
package main

import "fmt"

func main() {
	fmt.Println(plain("ready"))
}

func plain(status string) string { return "status: " + status }
