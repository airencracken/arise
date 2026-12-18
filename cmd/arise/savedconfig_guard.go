package main

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/merge"
)

// Advance only the expected image output. Never adopt the live file here:
// a config editor or postinst can change it before the next validation.
func (guard *packageMutationGuard) savedConfig(change merge.SavedConfigChange) {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	rel, err := filepath.Rel(guard.configRoot, change.Target)
	if err != nil || rel != "savedconfig" && !strings.HasPrefix(rel, "savedconfig/") || guard.snapshot.configEntries == nil {
		return
	}
	// Different slots can share savedconfig lookup names. Require a
	// fresh preview if another build of this package still needs them.
	for _, action := range guard.actions {
		if action.Atom != nil && action.Atom.CP() == change.CP && action.Atom.CPV() != change.CPV {
			return
		}
	}
	if change.Source == "" {
		delete(guard.snapshot.configEntries, rel)
		return
	}
	info, err := os.Lstat(change.Source)
	if err != nil || info.Mode() != change.Mode {
		return
	}
	if info.IsDir() {
		if _, known := guard.snapshot.configEntries[rel]; known {
			return
		}
	} else if !info.Mode().IsRegular() {
		return
	}
	digest := sha256.New()
	if err := writeStateHeader(digest, "portage-config", rel, info.Mode()); err != nil {
		return
	}
	if info.Mode().IsRegular() {
		// Check the copy's CONTENTS digest and compute the approved entry
		// hash from the same read of the staged file.
		h := md5.New()
		var stream stateStream
		if err := stream.writeContent(io.MultiWriter(h, digest), change.Source, stateEntry{info: info}); err != nil || hex.EncodeToString(h.Sum(nil)) != change.MD5 {
			return
		}
	}
	guard.snapshot.configEntries[rel] = hex.EncodeToString(digest.Sum(nil))
}

// Keep the diagnostic stable without disclosing configuration values.
func changedConfigPath(before, after map[string]string) string {
	var first string
	for _, entries := range []map[string]string{before, after} {
		for path := range entries {
			if before[path] != after[path] && (first == "" || path < first) {
				first = path
			}
		}
	}
	return first
}
