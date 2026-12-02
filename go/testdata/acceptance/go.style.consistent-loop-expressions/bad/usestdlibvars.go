package bad

import "net/http"

// OK writes a status as a bare number.
func OK(w http.ResponseWriter) {
	w.WriteHeader(200)
}
