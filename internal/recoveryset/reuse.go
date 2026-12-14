package recoveryset

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/binpkg"
)

// Old objects carry the original capture inputs. The new set signs both
// those inputs and its own plan's current configuration and source closure.
func objectCapture(m *Manifest, a Artifact) binpkg.CaptureProvenance {
	if a.OriginalCapture != nil {
		return *a.OriginalCapture
	}
	return binpkg.CaptureProvenance{Schema: binpkg.CaptureContextSchema, OperationKind: "recovery-object", ConfigurationFingerprint: m.Capture.ConfigurationFingerprint, RepositoryFingerprint: m.Capture.RepositoryFingerprint}
}

type reuseIndex struct {
	path      string
	artifacts map[string]Artifact
}

func reuseCandidates(req Request) (*reuseIndex, error) {
	id := req.ReuseSetID
	if id == "" {
		return nil, nil
	}
	if !filepath.IsLocal(id) || filepath.Base(id) != id || strings.HasPrefix(id, ".") || strings.ContainsAny(id, "\\\r\n") {
		return nil, fmt.Errorf("recovery set: invalid previous set ID")
	}
	path := filepath.Join(req.Directory, "sets", id)
	m, err := readSignedManifest(path)
	if err != nil {
		return nil, err
	}
	if m.SetID != id {
		return nil, fmt.Errorf("recovery set: previous set ID mismatch")
	}
	index := &reuseIndex{path: path, artifacts: map[string]Artifact{}}
	for _, a := range m.Artifacts {
		original := objectCapture(m, a)
		a.OriginalCapture = &original
		index.artifacts[a.CPV] = a
	}
	return index, nil
}

// Compare the complete current evidence, including absent paths, hardlinks,
// xattrs and VDB bytes. verifyCapturedArtifact hashes the staged link before
// signing it, so a corrupt object can never enter the new set.
func (idx *reuseIndex) link(used **Artifact) func(binpkg.RecoveryManifest, string) (bool, error) {
	if idx == nil {
		return nil
	}
	return func(fresh binpkg.RecoveryManifest, out string) (bool, error) {
		p := fresh.Package
		cpv := p.Category + "/" + p.Package + "-" + p.Version
		old, ok := idx.artifacts[cpv]
		if !ok {
			return false, nil
		}
		fresh.Capture = *old.OriginalCapture
		digest, err := fresh.SHA256()
		if err != nil || digest != old.ManifestSHA256 {
			return false, err
		}
		if old.Path != "artifacts/"+cpv+".tbz2" {
			return false, fmt.Errorf("recovery set: unexpected previous path for %s", cpv)
		}
		src := filepath.Join(idx.path, old.Path)
		if err := os.Link(src, out); err != nil {
			return false, fmt.Errorf("recovery set: link previous %s: %w", cpv, err)
		}
		info, err := os.Lstat(out)
		if err != nil || !info.Mode().IsRegular() {
			return false, fmt.Errorf("recovery set: invalid linked object for %s", cpv)
		}
		*used = &old
		return true, nil
	}
}
