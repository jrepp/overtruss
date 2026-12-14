// Package urlpath interpolates unescaped dynamic segments into URLs.
package urlpath

import (
	"fmt"
	"net/url"
)

// BuildSPIFFE permits fragment and path-segment injection via fleetID or clusterID.
func BuildSPIFFE(domain, fleetID, clusterID string) (*url.URL, error) {
	raw := fmt.Sprintf("spiffe://%s/fleet/%s/cluster/%s", domain, fleetID, clusterID)
	return url.Parse(raw)
}
