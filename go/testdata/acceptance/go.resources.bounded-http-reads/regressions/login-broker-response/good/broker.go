// Package broker bounds the bytes consumed from an identity service response.
package broker

import (
	"encoding/json"
	"io"
	"net/http"
)

// Session is metadata only; the fixture contains no credential values.
type Session struct {
	Authenticated bool   `json:"authenticated"`
	Subject       string `json:"subject"`
}

// Decode bounds input consumption; it does not certify payload validity or auth.
// The caller owns response-body closure.
func Decode(resp *http.Response) (Session, error) {
	var session Session
	err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&session)
	return session, err
}
