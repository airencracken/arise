// Package eapi describes recognized PMS dialects. EAPI names are opaque
// strings, never ordered numbers (PMS 2.1).
package eapi

import "github.com/airencracken/gentooling"

// Features adds Arise's worker availability to the shared PMS dialect.
type Features struct {
	gentooling.EAPIFeatures
	Executable bool
}

func Lookup(name string) Features {
	return Features{EAPIFeatures: gentooling.LookupEAPI(name), Executable: name == "7" || name == "8" || name == "9"}
}

func Known(name string) bool { return gentooling.KnownEAPI(name) }
