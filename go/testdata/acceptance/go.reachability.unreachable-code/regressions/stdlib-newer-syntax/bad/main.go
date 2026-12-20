// Command endpoint imports net/url so source-loading reaches newer stdlib syntax,
// and retains an unused URL helper that reachability must still report.
package main

import (
	"fmt"
	"net/url"
)

func main() {
	u, err := url.Parse("https://example.com/health")
	if err != nil {
		return
	}
	fmt.Println(endpointHost(u))
}

func endpointHost(u *url.URL) string { return u.Host }

func legacyScheme(u *url.URL) string { return u.Scheme }
