package bad

import "fmt"

// URL breaks for an IPv6 host.
func URL(host string, port int) string {
	return fmt.Sprintf("http://%s:%d/health", host, port)
}
