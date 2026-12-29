package recoveryset

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/portage"
)

// Cleanup is part of the signed set. Retain only selections this operation
// drops, never a copy of the whole world file that could erase later edits.
type Cleanup struct {
	World   string   `json:"world"`
	VDB     string   `json:"vdb"`
	Entries []string `json:"entries"`
}

func (c *Cleanup) validate(artifacts []Artifact) error {
	if c == nil {
		return nil
	}
	if !filepath.IsAbs(c.World) || !filepath.IsAbs(c.VDB) {
		return fmt.Errorf("recovery set: cleanup requires absolute world and VDB paths")
	}
	for _, entry := range c.Entries {
		if entry == "" || strings.ContainsAny(entry, "\x00\r\n\t #*") || !slices.ContainsFunc(artifacts, func(a Artifact) bool {
			return portage.PackageAtomMatches(entry, a.CPV, a.Slot, a.Repository)
		}) {
			return fmt.Errorf("recovery set: invalid cleanup selection %q", entry)
		}
	}
	return nil
}

func (r RestoreRequest) checkCleanup(c *Cleanup) error {
	if c == nil {
		return fmt.Errorf("this set has no cleanup record. Preview recover restore-set for package-only recovery")
	}
	if r.WorldFile != c.World || r.VDBDir != c.VDB {
		return fmt.Errorf("recovery set: cleanup world or VDB path differs from capture")
	}
	if len(c.Entries) == 0 {
		return nil
	}
	rel, err := filepath.Rel(r.RootDir, r.WorldFile)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("recovery set: world file outside restore root")
	}
	info, err := os.Lstat(r.WorldFile)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("recovery set: expected a regular world file")
	}
	return nil
}
