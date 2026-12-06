package truss

import (
	"bytes"
	"os"
	"testing"
)

// The binary carries both files, and callers get copies they may change.
func TestEmbeddedFiles(t *testing.T) {
	cases := []struct {
		name string
		get  func() []byte
		want string
	}{
		{"registry", DefaultRegistry, "schema: "},
		{"manual", Manual, "<!doctype html>"},
		{"map page", MapPage, `id="overtruss-map"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.get()
			if !bytes.Contains(got, []byte(tc.want)) {
				t.Fatalf("%s does not contain %q", tc.name, tc.want)
			}
			got[0] = 0
			if tc.get()[0] == 0 {
				t.Fatalf("%s: a caller's change reached the embedded copy", tc.name)
			}
		})
	}
}

func TestBootstrapMatchesSource(t *testing.T) {
	data, err := os.ReadFile("llms.txt")
	if err != nil {
		t.Fatal(err)
	}
	if Bootstrap() != string(data) {
		t.Fatal("embedded bootstrap differs from llms.txt")
	}
}

func TestSharedPoliciesMatchSource(t *testing.T) {
	data, err := os.ReadFile("shared-policies.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != SharedPolicies() {
		t.Fatal("embedded policy catalog differs from source")
	}
	catalog, err := ReadPolicyCatalog()
	if err != nil || len(catalog.Rules) == 0 {
		t.Fatalf("read shared policies: %v", err)
	}
}
