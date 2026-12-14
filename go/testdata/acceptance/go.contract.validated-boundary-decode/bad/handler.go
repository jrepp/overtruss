// Package bad decodes an HTTP request body without validating the struct.
package bad

import (
	"encoding/json"
	"io"
	"net/http"
)

// CreateOrder is the wire request shape.
type CreateOrder struct {
	SKU string
}

// Handle decodes directly from the bounded body without validating req.
func Handle(w http.ResponseWriter, r *http.Request) {
	var req CreateOrder
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req)
}
