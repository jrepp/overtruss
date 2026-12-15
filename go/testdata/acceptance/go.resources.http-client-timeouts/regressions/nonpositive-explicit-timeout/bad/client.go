// Package client shows explicitly configured clients that still have no deadline.
package client

import (
	"net/http"
	"time"
)

const disabled = time.Duration(0)

// Clients all disable http.Client's total request timeout.
func Clients() []*http.Client {
	return []*http.Client{
		{Timeout: 0},
		{Timeout: -time.Second},
		{Timeout: disabled},
		{nil, nil, nil, 0},
	}
}
