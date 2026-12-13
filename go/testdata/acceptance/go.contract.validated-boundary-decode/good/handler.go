// Package good validates every decoded HTTP request payload at the boundary.
package good

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// CreateOrder is the wire request shape.
type CreateOrder struct {
	SKU string
}

// Validate enforces boundary invariants on CreateOrder.
func (o CreateOrder) Validate() error {
	if o.SKU == "" {
		return errors.New("sku is required")
	}
	return nil
}

// Handle validates the decoded payload before passing it inward.
func Handle(w http.ResponseWriter, r *http.Request) {
	var req CreateOrder
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}
	if err := req.Validate(); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
}
