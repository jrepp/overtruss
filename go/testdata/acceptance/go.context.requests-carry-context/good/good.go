// Package good makes a request its caller can cancel.
package good

import (
	"context"
	"net/http"
)

// Fetch issues a request bound to ctx.
func Fetch(ctx context.Context, client *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, err
	}
	return client.Do(req)
}
