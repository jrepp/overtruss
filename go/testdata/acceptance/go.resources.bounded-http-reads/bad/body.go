// Package body reads HTTP bodies without a size limit.
package body

import (
	"encoding/json"
	"io"
	"net/http"
)

// ReadResponse reads an upstream response body without a bound.
func ReadResponse(resp *http.Response) ([]byte, error) {
	return io.ReadAll(resp.Body)
}

// DecodeRequest decodes a request body without MaxBytesReader or LimitReader.
func DecodeRequest(r *http.Request, dst any) error {
	return json.NewDecoder(r.Body).Decode(dst)
}
