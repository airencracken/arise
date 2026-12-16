package eapi_test

import (
	"testing"

	"github.com/airencracken/gentooling/pmscheck/eapiaudit"
)

// Include the actual pinned external readers, not just Arise's call sites.
func TestPMSEAPIComparisons(t *testing.T) {
	findings, err := eapiaudit.Check(t.Context(), "../..", "./...", "github.com/airencracken/gentooling")
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range findings {
		t.Error(finding)
	}
}
