// Package bad makes a request nobody can cancel.
package bad

import "net/http"

// Fetch issues a request without a context.
func Fetch(url string) (*http.Response, error) {
	return http.Get(url)
}
