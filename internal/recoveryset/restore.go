package recoveryset

import (
	"bytes"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/arise/internal/world"
)

type RestorePlan struct {
	Cleanup                    *Cleanup                `json:"undo_cleanup,omitempty"`
	Schema                     int                     `json:"schema"`
	SetID                      string                  `json:"set_id"`
	OperationID                string                  `json:"operation_id"`
	Artifacts                  []Artifact              `json:"artifacts"`
	Drift                      []string                `json:"drift,omitempty"`
	DriftApprovalSHA256        string                  `json:"drift_approval_sha256,omitempty"`
	CurrentConfiguration       binpkg.InputFingerprint `json:"current_configuration"`
	CurrentRepository          binpkg.InputFingerprint `json:"current_repository"`
	ReconstructedSourcesSHA256 string                  `json:"reconstructed_sources_sha256,omitempty"`
}

type RestoreRequest struct {
	UndoCleanup                      bool
	WorldFile                        string
	ConfigurationDir, RepositoryDir  string
	SetPath                          string
	RootDir                          string
	VDBDir                           string
	JournalDir                       string
	WorkDir                          string
	CurrentConfiguration             binpkg.InputFingerprint
	CurrentRepository                binpkg.InputFingerprint
	ApprovedDriftSHA256              string
	AllowLiveRoot                    bool
	ConfigProtect, ConfigProtectMask []string
	Merge                            func(context.Context, string, merge.MergeConfig) error
}

func checkRestoreJournal(request RestoreRequest) error {
	if request.JournalDir == "" {
		return nil
	}
	return journal.CheckIdle(request.JournalDir, request.RootDir)
}

func InspectRestore(request RestoreRequest) (*RestorePlan, error) {
	if err := checkRestoreJournal(request); err != nil {
		return nil, err
	}
	manifest, err := Read(request.SetPath)
	if err != nil {
		return nil, err
	}
	return inspectRestore(request, manifest)
}

func inspectRestore(request RestoreRequest, manifest *Manifest) (*RestorePlan, error) {
	_, err := readStatusForManifest(request.SetPath, manifest)
	if err != nil {
		return nil, err
	}
	// Verifying the archives can take minutes. Read the operator's current
	// inputs after that work, as close as possible to the approval check.
	if request.ConfigurationDir != "" {
		request.CurrentConfiguration, err = binpkg.FingerprintConfiguration(request.ConfigurationDir)
		if err != nil {
			return nil, fmt.Errorf("fingerprint Portage configuration: %w", err)
		}
	}
	if request.RepositoryDir != "" {
		request.CurrentRepository, err = binpkg.FingerprintRepositoryIdentity(request.RepositoryDir)
		if err != nil {
			return nil, fmt.Errorf("fingerprint repository identity: %w", err)
		}
	}
	artifacts := append([]Artifact(nil), manifest.Artifacts...)
	sort.Slice(artifacts, func(i, j int) bool {
		return artifacts[i].CaptureOrder > artifacts[j].CaptureOrder
	})
	plan := &RestorePlan{
		Schema: 1, SetID: manifest.SetID, OperationID: manifest.OperationID,
		Artifacts: artifacts, CurrentConfiguration: request.CurrentConfiguration,
		CurrentRepository: request.CurrentRepository,
	}
	if request.UndoCleanup {
		if err := request.checkCleanup(manifest.Cleanup); err != nil {
			return nil, err
		}
		plan.Cleanup = manifest.Cleanup
	}
	if manifest.Capture.ConfigurationFingerprint != request.CurrentConfiguration {
		plan.Drift = append(plan.Drift, "Portage configuration fingerprint differs from capture")
	}
	captured := manifest.Capture.RepositoryFingerprint
	if captured.Scope == "selected-repository-source-closure" && request.CurrentRepository.Scope == "repository-identity" {
		if candidate, ok := reconstructSources(request.RepositoryDir, manifest); ok {
			if candidate == captured {
				plan.CurrentRepository = candidate
			} else {
				// Bind any approval to the actual bytes we could reconstruct,
				// even when the original selection cannot be inferred.
				plan.ReconstructedSourcesSHA256 = candidate.SHA256
			}
		}
	}
	switch {
	case plan.ReconstructedSourcesSHA256 != "":
		plan.Drift = append(plan.Drift, "package and eclass fingerprints reconstructed from the recovery set differ from the captured selection")
	case captured.Scope != plan.CurrentRepository.Scope:
		plan.Drift = append(plan.Drift, fmt.Sprintf("cannot compare repository fingerprints from different scopes (captured %q, current %q)", captured.Scope, plan.CurrentRepository.Scope))
	case captured != plan.CurrentRepository:
		plan.Drift = append(plan.Drift, "repository fingerprint differs from capture")
	}
	if len(plan.Drift) > 0 {
		plan.DriftApprovalSHA256, err = restoreApprovalSHA256(*plan)
		if err != nil {
			return nil, err
		}
	}
	if request.VDBDir != "" {
		if err := request.checkSlots(artifacts); err != nil {
			return nil, err
		}
	}
	return plan, nil
}

func Restore(ctx context.Context, request RestoreRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if request.SetPath == "" || request.RootDir == "" || request.VDBDir == "" || request.JournalDir == "" {
		return fmt.Errorf("recovery set: restore requires set, ROOT, VDB and journal paths")
	}
	plan, err := InspectRestore(request)
	if err != nil {
		return err
	}
	if len(plan.Drift) > 0 && request.ApprovedDriftSHA256 != plan.DriftApprovalSHA256 {
		return fmt.Errorf("recovery set: restore drift requires approval digest %s", plan.DriftApprovalSHA256)
	}
	if len(plan.Drift) == 0 && request.ApprovedDriftSHA256 != "" {
		return fmt.Errorf("recovery set: drift approval was supplied but current inputs match")
	}
	if len(request.ConfigProtect) == 0 {
		request.ConfigProtect = []string{"/etc"}
	}
	workDir := request.WorkDir
	if workDir == "" {
		workDir = filepath.Join(filepath.Dir(request.SetPath), ".restore-work")
	}
	if err := os.MkdirAll(workDir, 0755); err != nil {
		return fmt.Errorf("recovery set: create restore work directory: %w", err)
	}
	lock, err := oplock.TryAcquireVDB(request.VDBDir)
	if err != nil {
		return fmt.Errorf("recovery set: acquire restore VDB lock: %w", err)
	}
	defer lock.Release()
	if err := checkRestoreJournal(request); err != nil {
		return err
	}
	// The preview may be stale. Check every replacement under the VDB lock
	// before recording a rollback or merging the first artifact.
	if request.UndoCleanup && len(plan.Cleanup.Entries) > 0 {
		selection, err := oplock.TryAcquirePath(request.WorldFile)
		if err != nil {
			return err
		}
		defer selection.Release()
		if err := request.checkCleanup(plan.Cleanup); err != nil {
			return err
		}
	}
	if err := request.checkSlots(plan.Artifacts); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := MarkStatus(request.SetPath, StatusPendingRollback, ""); err != nil {
		return err
	}
	mergePackage := request.Merge
	if mergePackage == nil {
		mergePackage = merge.Merge
	}
	for _, artifact := range plan.Artifacts {
		if err := ctx.Err(); err != nil {
			return err
		}
		artifactPath := filepath.Join(request.SetPath, filepath.FromSlash(artifact.Path))
		recoveryManifest, err := binpkg.ReadRecoveryManifest(artifactPath)
		if err != nil {
			return err
		}
		image, err := os.MkdirTemp(workDir, "image-*")
		if err != nil {
			return fmt.Errorf("recovery set: create restore image: %w", err)
		}
		restoreErr := func() error {
			defer os.RemoveAll(image)
			if err := binpkg.Extract(ctx, artifactPath, image); err != nil {
				return fmt.Errorf("recovery set: extract %s: %w", artifact.CPV, err)
			}
			if err := artifact.Directories.restore(image); err != nil {
				return fmt.Errorf("recovery set: restore directories for %s: %w", artifact.CPV, err)
			}
			metadata, original, err := restoreVDBMetadata(recoveryManifest)
			if err != nil {
				return err
			}
			targetVDB := filepath.Join(request.VDBDir, recoveryManifest.Package.Category,
				recoveryManifest.Package.Package+"-"+recoveryManifest.Package.Version)
			cfg := merge.MergeConfig{
				RootDir: request.RootDir, VdbDir: request.VDBDir,
				Category: recoveryManifest.Package.Category, Package: recoveryManifest.Package.Package,
				Version: recoveryManifest.Package.Version, JournalDir: request.JournalDir,
				AllowLiveRoot: request.AllowLiveRoot,
				ConfigProtect: request.ConfigProtect, ConfigProtectMask: request.ConfigProtectMask,
				RestoreVDB:  true,
				VDBLockHeld: true,
				VDBMetadata: metadata,
			}
			cfg.ReplacedVDBPath, err = restoreReplacementForMove(request.VDBDir, recoveryManifest.Package.Category,
				recoveryManifest.Package.Package, strings.TrimSpace(metadata["SLOT"]), targetVDB, artifact.MovedToSlot)
			if err != nil {
				return err
			}
			// An uninstalled package needs the new-install collision checks.
			// Only an actual predecessor can supply replacement ownership.
			cfg.AllowLiveReplacement = cfg.ReplacedVDBPath != ""
			cfg.BeforeCommit = func() error {
				return restoreContents(request.RootDir, targetVDB, original, recoveryManifest.MissingOwnership())
			}
			if err := mergePackage(ctx, image, cfg); err != nil {
				return fmt.Errorf("recovery set: restore %s: %w", artifact.CPV, err)
			}
			return nil
		}()
		if restoreErr != nil {
			return restoreErr
		}
	}
	if request.UndoCleanup && len(plan.Cleanup.Entries) > 0 {
		if err := world.ChangeSelectionsLocked(request.RootDir, request.JournalDir, request.WorldFile, plan.Cleanup.Entries, true); err != nil {
			return fmt.Errorf("packages restored but world update failed: %w", err)
		}
	}
	if err := MarkStatus(request.SetPath, StatusPendingVerification, ""); err != nil {
		return fmt.Errorf("recovery set: packages restored but status update failed: %w", err)
	}
	return nil
}

func checkRestoreSlots(vdbDir string, artifacts []Artifact) error {
	return (RestoreRequest{VDBDir: vdbDir}).checkSlots(artifacts)
}

func (r RestoreRequest) checkSlots(artifacts []Artifact) error {
	vdbDir := r.VDBDir
	for _, artifact := range artifacts {
		parsed, err := atom.Parse("=" + artifact.CPV)
		if err != nil || parsed.Version == nil || artifact.Slot == "" {
			return fmt.Errorf("recovery set: invalid restore identity %s", artifact.CPV)
		}
		target := filepath.Join(vdbDir, artifact.CPV)
		existing, err := restoreReplacementForMove(vdbDir, parsed.Category, parsed.Package, artifact.Slot, target, artifact.MovedToSlot)
		if err != nil {
			return err
		}
		if r.UndoCleanup && existing != "" && existing != target {
			return fmt.Errorf("undo would replace %s with %s. Review recover restore-set separately", existing, artifact.CPV)
		}
	}
	return nil
}

// Recovery can replace a newer version, or replay an already restored package.
// Select by installed slot, preserving every parallel slot and refusing an
// ambiguous database rather than choosing an arbitrary owner.
func restoreReplacement(vdbDir, category, packageName, slot, target string) (string, error) {
	return restoreReplacementForMove(vdbDir, category, packageName, slot, target, "")
}

// The signed set may identify the precise slot to which this CPV moved.
// Never infer permission to replace a parallel slot from its version alone.
func restoreReplacementForMove(vdbDir, category, packageName, slot, target, movedTo string) (string, error) {
	directory := filepath.Join(vdbDir, category)
	entries, err := os.ReadDir(directory)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("recovery set: inspect installed slot: %w", err)
	}
	var replacement string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		installed, err := atom.Parse(category + "/" + entry.Name())
		if err != nil || installed.Package != packageName || installed.Version == nil {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		if err := vdb.RequireKnownEAPI(path); err != nil {
			return "", err
		}
		installedSlot, err := os.ReadFile(filepath.Join(path, "SLOT"))
		if err != nil {
			return "", fmt.Errorf("recovery set: read installed slot %s: %w", path, err)
		}
		current, _, _ := strings.Cut(strings.TrimSpace(string(installedSlot)), "/")
		if current != strings.SplitN(slot, "/", 2)[0] {
			if path != target {
				continue
			}
			if movedTo == "" || current != movedTo {
				return "", fmt.Errorf("recovery set: target %s belongs to another slot", path)
			}
		}
		if replacement != "" {
			return "", fmt.Errorf("recovery set: multiple installed versions of %s/%s in slot %s", category, packageName, slot)
		}
		replacement = path
	}
	return replacement, nil
}

func restoreVDBMetadata(manifest *binpkg.RecoveryManifest) (map[string]string, []byte, error) {
	metadata := make(map[string]string)
	var original []byte
	for _, item := range manifest.SourceVDB {
		if item.Type != "file" {
			continue
		}
		content, err := base64.StdEncoding.DecodeString(item.ContentBase64)
		if err != nil {
			return nil, nil, fmt.Errorf("recovery set: decode VDB file %s: %w", item.Path, err)
		}
		switch item.Path {
		case "CONTENTS":
			original = content
			continue
		case ".environment":
			continue
		case "environment.bz2":
			reader := bzip2.NewReader(bytes.NewReader(content))
			_, err = io.Copy(io.Discard, reader)
			if err != nil {
				return nil, nil, fmt.Errorf("recovery set: decompress saved environment: %w", err)
			}
		}
		if filepath.Base(item.Path) != item.Path || strings.ContainsAny(item.Path, `/\`+"\x00") {
			return nil, nil, fmt.Errorf("recovery set: nested VDB file %q cannot be restored transactionally", item.Path)
		}
		metadata[item.Path] = string(content)
	}
	for _, required := range []string{"CATEGORY", "PF", "SLOT", "EAPI"} {
		if strings.TrimSpace(metadata[required]) == "" {
			return nil, nil, fmt.Errorf("recovery set: saved VDB omits required %s", required)
		}
	}
	return metadata, original, nil
}

func restoreApprovalSHA256(plan RestorePlan) (string, error) {
	document := struct {
		Cleanup                    *Cleanup                `json:"undo_cleanup,omitempty"`
		Schema                     int                     `json:"schema"`
		SetID                      string                  `json:"set_id"`
		OperationID                string                  `json:"operation_id"`
		Artifacts                  []Artifact              `json:"artifacts"`
		Drift                      []string                `json:"drift"`
		CurrentConfiguration       binpkg.InputFingerprint `json:"current_configuration"`
		CurrentRepository          binpkg.InputFingerprint `json:"current_repository"`
		ReconstructedSourcesSHA256 string                  `json:"reconstructed_sources_sha256,omitempty"`
	}{
		Cleanup: plan.Cleanup, Schema: plan.Schema, SetID: plan.SetID, OperationID: plan.OperationID,
		Artifacts: plan.Artifacts, Drift: plan.Drift,
		CurrentConfiguration: plan.CurrentConfiguration, CurrentRepository: plan.CurrentRepository,
		ReconstructedSourcesSHA256: plan.ReconstructedSourcesSHA256,
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		return "", fmt.Errorf("recovery set: encode restore approval: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// The merge decides which paths we own. For matching paths retain the
// package's original digest, even when the captured file was locally edited.
// Otherwise a later restore could mistake the edit for a package default.
func restoreContents(root, target string, original []byte, absent map[string]string) error {
	path := filepath.Join(target, "CONTENTS")
	merged, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimSuffix(string(merged), "\n"), "\n")
	byPath := make(map[string]int, len(lines))
	for i, line := range lines {
		if entry, ok := contents.ParseLine(line); ok {
			byPath[entry.Path] = i
		}
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer tree.Close()
	var out strings.Builder
	for line := range strings.SplitSeq(string(original), "\n") {
		entry, ok := contents.ParseLine(line)
		if !ok {
			continue
		}
		if i, exists := byPath[entry.Path]; exists {
			current, _ := contents.ParseLine(lines[i])
			if current.Type != entry.Type || current.LinkTarget != entry.LinkTarget || (entry.Type == "obj" && !contents.ValidDigest(entry.MD5)) {
				continue
			}
			lines[i] = ""
			delete(byPath, entry.Path)
		} else {
			// Keep evidence for missing files only while they remain absent.
			rel := strings.TrimPrefix(entry.Path, "/")
			if absent[rel] != entry.Type || !filepath.IsLocal(rel) || filepath.Clean(rel) != rel {
				continue
			}
			if _, err := tree.Lstat(rel); err == nil {
				continue
			} else if !os.IsNotExist(err) {
				return err
			}
			delete(absent, rel)
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	// Keep actual destinations of protected updates and consumed ._cfg files.
	for _, line := range lines {
		if line != "" {
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	return os.WriteFile(path, []byte(out.String()), 0644)
}

// A signed set records old packages and planned additions, not the original
// source list. These are only candidates. Moves, removals, or overlays can
// make the selection ambiguous. Only exact agreement proves equivalence.
func reconstructSources(root string, manifest *Manifest) (binpkg.InputFingerprint, bool) {
	if root == "" {
		return binpkg.InputFingerprint{}, false
	}
	data, err := os.ReadFile(filepath.Join(root, "profiles", "repo_name"))
	name := strings.TrimSpace(string(data))
	if err != nil || !atom.ValidRepositoryName(name) {
		return binpkg.InputFingerprint{}, false
	}
	var inputs []binpkg.FingerprintInput
	add := func(cpv, repo string) bool {
		if repo != name {
			return false
		}
		a, err := atom.ParsePackageAtom("=" + cpv)
		if err != nil || a.Version == nil || a.CPV() != cpv {
			return false
		}
		// Never use paths from the manifest or follow a substituted directory.
		for _, dir := range []string{a.Category, a.CP(), "eclass"} {
			info, err := os.Lstat(filepath.Join(root, dir))
			if err != nil || !info.IsDir() {
				return false
			}
		}
		inputs = append(inputs, binpkg.SelectedSourceInputs(name, root, a.CP())...)
		return true
	}
	for _, a := range manifest.Artifacts {
		if !add(a.CPV, a.Repository) {
			return binpkg.InputFingerprint{}, false
		}
	}
	for _, a := range manifest.Additions {
		if !add(a.CPV, a.Repository) {
			return binpkg.InputFingerprint{}, false
		}
	}
	candidate, err := binpkg.FingerprintSelectedSourceClosure(inputs)
	return candidate, err == nil
}
