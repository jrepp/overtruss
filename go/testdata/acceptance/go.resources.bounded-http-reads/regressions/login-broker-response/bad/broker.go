// Package broker decodes an identity service response without a size bound.
package broker

import (
	"encoding/json"
	"net/http"
)

// Session is metadata only; the fixture contains no credential values.
type Session struct {
	Authenticated bool   `json:"authenticated"`
	Subject       string `json:"subject"`
}

// Decode reads the broker response. The caller owns response-body closure.
func Decode(resp *http.Response) (Session, error) {
	var session Session
	err := json.NewDecoder(resp.Body).Decode(&session)
	return session, err
}
