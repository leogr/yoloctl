package main

// archyAstra's review fixtures for S5 r2 (f9551871), kept as regression
// tests: they fail on r2.

import (
	"fmt"
	"reflect"
	"testing"
)

// Use S4's endpoint JSON and S5's production mapping into the confirmation.
func TestAstraR2ReviewDisplayEndpointPermission(t *testing.T) {
	const body = `{"preview_digest":"%s","manifest_only":true,"network":{"mode":"confined","egress":[{"capability":"project.net","policy":"registry","endpoints":[{"host":"packages.example.test","ports":[%d],"allow_encoded_slash":%t}],"binaries":["/usr/bin/curl"]}]}}`
	base, err := templatePreviewLines([]byte(fmt.Sprintf(body, "a", 443, false)))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		port  int
		slash bool
	}{{"change port", 8443, false}, {"change encoded-slash permission", 443, true}} {
		t.Run(tc.name, func(t *testing.T) {
			other, err := templatePreviewLines([]byte(fmt.Sprintf(body, "b", tc.port, tc.slash)))
			if err != nil {
				t.Fatal(err)
			}
			if reflect.DeepEqual(base.Lines, other.Lines) {
				t.Fatalf("two different grants have identical confirmation lines: %+v", other.Lines)
			}
		})
	}
}
