// Package client uses HTTP clients without timeouts.
package client

import "net/http"

// SharedClient returns http.DefaultClient, which has zero timeout.
func SharedClient() *http.Client {
	return http.DefaultClient
}

// BareClient constructs an http.Client with no Timeout field.
func BareClient() *http.Client {
	return &http.Client{}
}
