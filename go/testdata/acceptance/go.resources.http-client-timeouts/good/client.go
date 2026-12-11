// Package client constructs HTTP clients with explicit timeouts.
package client

import (
	"net/http"
	"time"
)

// BoundedClient returns an http.Client with an explicit Timeout.
func BoundedClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second}
}
