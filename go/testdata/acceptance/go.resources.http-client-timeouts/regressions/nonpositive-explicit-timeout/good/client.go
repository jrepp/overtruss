// Package client gives each HTTP client a positive request timeout.
package client

import (
	"net/http"
	"time"
)

const deadline = 15 * time.Second

// Clients all have a positive total request timeout.
func Clients() []*http.Client {
	return []*http.Client{
		{Timeout: time.Second},
		{Timeout: 2 * time.Second},
		{Timeout: deadline},
		{nil, nil, nil, time.Second},
	}
}
