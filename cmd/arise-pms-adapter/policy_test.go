package main

import (
	"testing"

	"github.com/airencracken/gentooling/pmscheck"
)

func TestPMSProfilePolicy(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range pmscheck.PolicyCases(api) {
			t.Run(api+"/"+tc.Name, func(t *testing.T) {
				got, err := policyAnswer(request{ID: 1, EAPI: api, Op: "profile-policy", Args: tc.Args})
				if err != nil || got != tc.Want {
					t.Fatalf("got %q %v, want %q", got, err, tc.Want)
				}
			})
		}
	}
}
