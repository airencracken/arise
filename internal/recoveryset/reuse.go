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

// ReuseDecision describes one verified capture. Bytes counts linked archive bytes.
type ReuseDecision struct {
	DirectoryCount int
	CPV, Reason    string
	Reused         bool
	Bytes          int64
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
func (idx *reuseIndex) link(used **Artifact, decision *ReuseDecision) func(binpkg.RecoveryManifest, string) (bool, error) {
	if idx == nil {
		return nil
	}
	return func(fresh binpkg.RecoveryManifest, out string) (bool, error) {
		p := fresh.Package
		cpv := p.Category + "/" + p.Package + "-" + p.Version
		old, ok := idx.artifacts[cpv]
		if !ok {
			decision.Reason = "no previous archive"
			return false, nil
		}
		if old.Path != "artifacts/"+cpv+".tbz2" {
			return false, fmt.Errorf("recovery set: unexpected previous path for %s", cpv)
		}
		src := filepath.Join(idx.path, old.Path)
		fresh.Capture = *old.OriginalCapture
		digest, err := fresh.SHA256()
		if err != nil {
			return false, err
		}
		// Recompute against the immutable archive, even on a second resume.
		old.Directories = nil
		decision.Reason = "unchanged"
		if digest != old.ManifestSHA256 {
			info, err := os.Lstat(src)
			if err != nil || !info.Mode().IsRegular() {
				return false, fmt.Errorf("recovery set: missing or invalid previous archive for %s", cpv)
			}
			prior, err := binpkg.ReadRecoveryManifest(src)
			if err != nil {
				return false, err
			}
			priorDigest, err := prior.SHA256()
			if err != nil || priorDigest != old.ManifestSHA256 {
				return false, fmt.Errorf("recovery set: previous manifest mismatch for %s", cpv)
			}
			old.Directories, decision.Reason = reuseChanges(prior, &fresh)
			if old.Directories == nil {
				return false, nil
			}
			decision.DirectoryCount = len(old.Directories.Entries)
		}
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
