package semver

import (
	"strings"
	"testing"
)

const (
	testModule   = "example.test/m"
	testV123     = "v1.2.3"
	wantNotValid = "not a valid Go release tag"
	wantNotNewer = "not newer"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		version string
		module  string
		latest  string
		wantErr string
	}{
		{name: "v0 ok", version: "v0.1.0", module: testModule},
		{name: "v1 ok", version: testV123, module: testModule},
		{name: "candidate ok", version: "v1.2.3-rc.1", module: testModule},
		{name: "newer than latest", version: "v1.3.0", module: testModule, latest: "v1.2.9"},
		{name: "v2 module path", version: "v2.0.0", module: testModule + "/v2"},

		{name: "missing v", version: "1.2.3", module: testModule, wantErr: wantNotValid},
		{name: "not semver", version: "v1.2", module: testModule, wantErr: wantNotValid},
		{name: "incompatible", version: "v2.0.0+incompatible", module: testModule, wantErr: wantNotValid},
		{name: "v2 without suffix", version: "v2.0.0", module: testModule, wantErr: "must end in"},
		{name: "not newer", version: testV123, module: testModule, latest: testV123, wantErr: wantNotNewer},
		{name: "older", version: "v1.2.2", module: testModule, latest: testV123, wantErr: wantNotNewer},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.version, tc.module, tc.latest)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate(%q) = %v, want nil", tc.version, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate(%q) = nil, want error containing %q", tc.version, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate(%q) = %v, want error containing %q", tc.version, err, tc.wantErr)
			}
		})
	}
}

func TestRefuseV2(t *testing.T) {
	for _, ok := range []string{"v0.1.0", "v1.2.3", "v1.2.3-rc.1"} {
		if err := RefuseV2(ok); err != nil {
			t.Fatalf("RefuseV2(%q) = %v, want nil", ok, err)
		}
	}
	if err := RefuseV2("v2.0.0"); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("RefuseV2(v2.0.0) = %v, want not supported", err)
	}
}
