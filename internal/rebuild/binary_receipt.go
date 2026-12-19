package rebuild

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/vdb"
)

// A minimal binary can arrive without a recipe or any phase state. Record
// that fact at install time. Never infer it from missing installed files.
const binaryReceipt = "ARISE_BINARY_NO_HOOKS"

func lifecycleFile(name string) bool {
	// The merge writes .environment with MERGE_DATE for every package.
	// Saved phase state is in environment.bz2.
	return strings.HasSuffix(name, ".ebuild") || name == "ARISE_PHASE_ENV_ABI" ||
		name == "environment.bz2" || name == "environment"
}

func recordHooklessBinary(metadata map[string]string, raw map[string][]byte) {
	// The package manager owns this field, even if a repacked binary
	// includes a marker from a previous installation.
	delete(metadata, binaryReceipt)
	if phases := metadata["DEFINED_PHASES"]; phases != "" && phases != "-" {
		return
	}
	for name := range raw {
		if lifecycleFile(name) {
			return
		}
	}
	metadata["DEFINED_PHASES"] = "-"
	metadata[binaryReceipt] = "1 " + metadata["CATEGORY"] + "/" + metadata["PF"] + " " + metadata["EAPI"]
}

// IsHooklessBinary permits removal of a recorded minimal binary only while
// its identity and phase metadata agree and no lifecycle file has appeared.
func IsHooklessBinary(dir string) bool {
	marker, err := readRemovalFile(dir, binaryReceipt)
	if err != nil {
		return false
	}
	category, pf := filepath.Base(filepath.Dir(dir)), filepath.Base(dir)
	cpv := category + "/" + pf
	if _, _, version, err := atom.SplitCPV(cpv); err != nil || version == "" {
		return false
	}
	api, err := vdb.ReadKnownEAPI(dir)
	if err != nil || string(marker) != "1 "+cpv+" "+api+"\n" {
		return false
	}
	if st, err := os.Lstat(filepath.Join(dir, "CONTENTS")); err != nil || !st.Mode().IsRegular() {
		return false
	}
	for name, want := range map[string]string{"CATEGORY": category, "PF": pf, "DEFINED_PHASES": "-", "EAPI": api} {
		data, err := readRemovalFile(dir, name)
		if err != nil || string(data) != want+"\n" {
			return false
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if lifecycleFile(entry.Name()) {
			return false
		}
	}
	return true
}
