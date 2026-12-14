// Package urlpath constructs URLs from escaped or structured components.
package urlpath

import "net/url"

// BuildSPIFFE constructs a SPIFFE URI with escaped path segments.
func BuildSPIFFE(domain, fleetID, clusterID string) *url.URL {
	return &url.URL{
		Scheme: "spiffe",
		Host:   domain,
		Path:   "/fleet/" + url.PathEscape(fleetID) + "/cluster/" + url.PathEscape(clusterID),
	}
}
