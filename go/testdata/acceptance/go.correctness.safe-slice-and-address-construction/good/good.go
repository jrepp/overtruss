// Package good sizes by capacity and joins host and port properly.
package good

import (
	"net"
	"strconv"
)

// Squares appends into reserved capacity.
func Squares() []int {
	out := make([]int, 0, 5)
	for i := range 5 {
		out = append(out, i*i)
	}
	return out
}

// URL works for IPv4, IPv6 and names.
func URL(host string, port int) string {
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/health"
}
