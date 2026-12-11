// Package body bounds every HTTP body read.
package body

import (
	"encoding/json"
	"io"
	"net/http"
)

const maxBodyBytes = 1 << 20

// ReadResponse reads an upstream response body with an explicit byte limit.
func ReadResponse(resp *http.Response) ([]byte, error) {
	return io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
}

// DecodeRequest bounds an inbound request body before decoding JSON.
func DecodeRequest(w http.ResponseWriter, r *http.Request, dst any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(dst)
}
