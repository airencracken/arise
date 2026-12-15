package vdb

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ReadEffectiveIUSE returns nil for older records that lack the field. An
// explicitly empty installation-time domain must stay empty on profile changes.
func ReadEffectiveIUSE(directory string) ([]string, error) {
	path := filepath.Join(directory, "IUSE_EFFECTIVE")
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid installed metadata file %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(data)), nil
}
