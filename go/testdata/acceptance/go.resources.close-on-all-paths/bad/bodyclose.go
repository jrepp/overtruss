// Package bad leaks the resources it opens.
package bad

import "net/http"

// Status reads the status and leaves the body open.
func Status(client *http.Client, req *http.Request) (int, error) {
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	return resp.StatusCode, nil
}
