package metadata

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
)

// Only compare declarations used for selecting and executing a source
// package. Installed slot bindings are applied after this comparison.
var sourceFields = [...]string{
	"EAPI", "SLOT", "IUSE", "REQUIRED_USE", "KEYWORDS", "LICENSE",
	"RESTRICT", "PROPERTIES", "SRC_URI", "BDEPEND", "DEPEND", "RDEPEND", "PDEPEND", "IDEPEND",
}

func sourceValue(name, raw string) string {
	fields := strings.Fields(raw)
	if name == "IUSE" || name == "INHERITED" {
		slices.Sort(fields)
	}
	value := strings.Join(fields, " ")
	if name == "SLOT" {
		if slot, sub, ok := strings.Cut(value, "/"); ok && slot == sub {
			return slot
		}
	}
	return value
}

// SourceFingerprint binds a selected recipe to the worker's global-scope
// metadata. Keep the order of dependency alternatives and SRC_URI entries.
func SourceFingerprint(fields map[string]string) string {
	h := sha256.New()
	for _, key := range sourceFields {
		if key == "IDEPEND" && fields["EAPI"] == "7" {
			continue
		}
		h.Write([]byte(key + "=" + sourceValue(key, fields[key]) + "\x00"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func SourceFieldChanged(api, key, old, value string) bool {
	if old == value || api == "7" && key == "IDEPEND" {
		return false
	}
	// These declarations are available across build phases even though the
	// resolver does not carry them in the selected recipe fingerprint.
	// DEFINED_PHASES is derived from the functions currently present. Saved
	// environments can add or remove hooks after global metadata evaluation.
	switch key {
	case "DESCRIPTION", "HOMEPAGE", "INHERITED":
	default:
		if !slices.Contains(sourceFields[:], key) {
			return false
		}
	}
	return sourceValue(key, old) != sourceValue(key, value)
}
