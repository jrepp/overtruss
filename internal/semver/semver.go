// Package semver validates release versions against Go module conventions.
package semver

import (
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/mod/semver"
)

// tagRE matches a Go release tag: vX.Y.Z with an optional -prerelease and no
// build metadata. It rejects short forms (v1.2), pseudo-versions with build
// metadata, and +incompatible.
var tagRE = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// RefuseV2 reports whether version bumps the major version past v1. OverTruss
// stays at v0/v1: a v2+ tag requires renaming the Go module path and every
// import path, so it is refused rather than allowed to slip through.
func RefuseV2(version string) error {
	if major := semver.Major(version); major != "" && major != "v0" && major != "v1" {
		return fmt.Errorf("major version %s is not supported: OverTruss stays at v0/v1, and a v2+ bump would rename the module path and every import", major)
	}
	return nil
}

// Validate reports whether version is a valid Go release tag for a module at
// modulePath. When latest is non-empty, version must be strictly newer than it.
//
// Go requires a leading "v", and from v2 onward the module path must carry a
// "/vN" suffix.
func Validate(version, modulePath, latest string) error {
	if !tagRE.MatchString(version) {
		return fmt.Errorf("version %q is not a valid Go release tag (want vX.Y.Z or vX.Y.Z-prerelease)", version)
	}
	if major := semver.Major(version); major != "v0" && major != "v1" {
		if !strings.HasSuffix(modulePath, "/"+major) {
			return fmt.Errorf("module path %q must end in %q for version %s", modulePath, "/"+major, version)
		}
	}
	if latest != "" && semver.Compare(version, latest) <= 0 {
		return fmt.Errorf("version %q is not newer than the latest tag %q", version, latest)
	}
	return nil
}
