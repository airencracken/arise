package merge

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/configprotect"
	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/eprefix"
	"github.com/airencracken/arise/internal/filemeta"
	"github.com/airencracken/arise/internal/imagepolicy"
	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/dsnet/compress/bzip2"
	"golang.org/x/sys/unix"
)

const envSuffix = ".environment"

// SlotReplacement describes a second predecessor at the incoming CPV.
// Its VDB path is always derived from the incoming package, never supplied.
type SlotReplacement struct {
	Slot                        string
	BeforeRemoval, AfterRemoval func() error
}

// MergeConfig holds the target paths for a merge operation.
type MergeConfig struct {
	EPrefix                  string
	Builder                  *imagepolicy.Builder
	RootDir                  string
	VdbDir                   string
	Category                 string
	Package                  string
	Version                  string
	JournalDir               string            // non-empty enables durable rollback journaling
	Journal                  *journal.Journal  // optional active journal begun by the wider rebuild transaction
	AllowLiveRoot            bool              // requires the explicit live-root journal entry point
	AllowLiveReplacement     bool              // exact same-version, lifecycle-free canary only
	VDBLockHeld              bool              // caller owns the operation-wide VDB lock
	ReplacedVDBPath          string            // predecessor, including the same VDB path on reinstall
	VDBMetadata              map[string]string // validated Portage-readable metadata files
	SameCPV                  *SlotReplacement
	BeforeReplacementRemoval func() error
	AfterReplacementRemoval  func() error
	BeforeCommit             func() error
	OnSavedConfig            func(SavedConfigChange)
	AfterPreimageBatch       func() error // recovery-boundary test/instrumentation hook
	AfterPayloadSync         func() error // last fallible checkpoint before journal commit
	AfterCommit              func() error // Portage-compatible lifecycle; failure never rolls back the committed package
	ConfigProtect            []string     // nil takes the Prefix default, empty disables protection
	ConfigProtectMask        []string
	RestoreVDB               bool // recovery preserves saved metadata and can replace verified defaults
	PreserveLibs             bool
	Environment              []byte // normalized package environment snapshot
	OnNotice                 func(class, message string)
	OnStage                  func(stage string)
	OnProgress               func(stage string, current, total int)
	keepMarkers              map[string]os.FileInfo // validated existing keepdir markers, keyed by image path
}

// PostCommitError reports lifecycle work that failed after payload and VDB
// commit. Callers must not retry or roll back the package transaction as if it
// had failed before commit.
type PostCommitError struct{ Err error }

func (e *PostCommitError) Error() string {
	return fmt.Sprintf("merge: post-commit lifecycle: %v", e.Err)
}
func (e *PostCommitError) Unwrap() error { return e.Err }

// VdbPath returns the VDB entry path for the merge config.
func (c MergeConfig) VdbPath() string {
	return filepath.Join(c.VdbDir, c.Category, c.Package+"-"+c.Version)
}

func (c MergeConfig) vdbPath() string {
	return c.VdbPath()
}

func (cfg MergeConfig) validateMetadata() error {
	level, present := cfg.VDBMetadata["EAPI"]
	if present {
		level = strings.TrimSuffix(level, "\n")
		if !eapi.Lookup(level).Known {
			return fmt.Errorf("merge: unsupported EAPI %q", level)
		}
	}
	// An exact recovery restores the historical record without dispatching
	// package phases. New installs must satisfy the recorded constraints.
	if !cfg.RestoreVDB {
		if err := depstring.CheckBuiltRequiredUse(cfg.VDBMetadata); err != nil {
			return fmt.Errorf("merge: %s/%s-%s: %w", cfg.Category, cfg.Package, cfg.Version, err)
		}
	}
	for _, key := range []string{"BDEPEND", "DEPEND", "IDEPEND", "PDEPEND", "RDEPEND", "REQUIRED_USE"} {
		if problem := depstring.MetadataProblem(key, cfg.VDBMetadata[key], level); problem != "" {
			return fmt.Errorf("merge: invalid %s for %s/%s-%s: %s", key, cfg.Category, cfg.Package, cfg.Version, problem)
		}
	}
	return nil
}

// Verify the two distinct identities under the mutation lock. A same-CPV
// record in another slot cannot be silently overwritten during an upgrade.
func (cfg MergeConfig) checkSlotReplacement() error {
	path := cfg.vdbPath()
	if cfg.SameCPV == nil {
		if cfg.ReplacedVDBPath != "" && filepath.Clean(cfg.ReplacedVDBPath) != filepath.Clean(path) {
			if _, err := os.Lstat(path); err == nil {
				return fmt.Errorf("merge: unreviewed additional predecessor %s", path)
			} else if !os.IsNotExist(err) {
				return err
			}
		}
		return nil
	}
	if cfg.Journal == nil && cfg.JournalDir == "" {
		return fmt.Errorf("merge: slot replacement requires a journal")
	}
	mainSlot := func(s string) string { slot, _, _ := strings.Cut(strings.TrimSpace(s), "/"); return slot }
	targetSlot := mainSlot(cfg.VDBMetadata["SLOT"])
	if targetSlot == "" || cfg.SameCPV.Slot == "" || cfg.SameCPV.Slot == targetSlot || cfg.ReplacedVDBPath == "" || filepath.Clean(cfg.ReplacedVDBPath) == filepath.Clean(path) {
		return fmt.Errorf("merge: invalid additional slot replacement")
	}
	primary, err := atom.Parse(cfg.Category + "/" + filepath.Base(cfg.ReplacedVDBPath))
	if err != nil || primary.Version == nil || primary.Package != cfg.Package || filepath.Dir(cfg.ReplacedVDBPath) != filepath.Dir(path) {
		return fmt.Errorf("merge: additional replacement requires a predecessor of the same package")
	}
	for _, item := range []struct{ path, slot string }{{path, cfg.SameCPV.Slot}, {cfg.ReplacedVDBPath, targetSlot}} {
		data, err := os.ReadFile(filepath.Join(item.path, "SLOT"))
		if err != nil {
			return fmt.Errorf("merge: read predecessor slot: %w", err)
		}
		if mainSlot(string(data)) != item.slot {
			return fmt.Errorf("merge: predecessor slot changed for %s", item.path)
		}
	}
	return nil
}

func (cfg *MergeConfig) validateLiveTargets(destDir string) error {
	if filepath.Clean(cfg.RootDir) == string(filepath.Separator) && cfg.AllowLiveRoot {
		if _, err := os.Lstat(cfg.vdbPath()); err == nil && !cfg.AllowLiveReplacement {
			return fmt.Errorf("merge: live new-install canary refuses existing VDB entry %s", cfg.vdbPath())
		} else if !os.IsNotExist(err) {
			if err != nil {
				return fmt.Errorf("merge: inspect live canary VDB entry: %w", err)
			}
		}
		if cfg.AllowLiveReplacement {
			replacedVDB := cfg.ReplacedVDBPath
			if replacedVDB == "" {
				replacedVDB = cfg.vdbPath()
			}
			var additional []string
			if cfg.SameCPV != nil {
				additional = []string{cfg.vdbPath()}
			}
			if err := cfg.validateReplacementTargets(destDir, replacedVDB, additional...); err != nil {
				return err
			}
		} else if err := validateLiveNewInstallTargets(destDir, cfg.RootDir, cfg.ConfigProtect, cfg.ConfigProtectMask, cfg.VDBMetadata["EAPI"]); err != nil {
			return err
		}
	}
	return nil
}

// Merge walks the destDir and installs every entry into the root filesystem
// under cfg.RootDir, then writes a VDB CONTENTS record and an environment file.
func Merge(ctx context.Context, destDir string, cfg MergeConfig) (returnErr error) {
	if err := cfg.preparePrefix(destDir); err != nil {
		return err
	}
	if err := cfg.validateMetadata(); err != nil {
		return err
	}
	if !cfg.VDBLockHeld {
		lock, err := oplock.TryAcquireVDBContext(ctx, cfg.VdbDir)
		if err != nil {
			return fmt.Errorf("merge: %w", err)
		}
		defer func() {
			if releaseErr := lock.Release(); releaseErr != nil && returnErr == nil {
				returnErr = fmt.Errorf("merge: %w", releaseErr)
			}
		}()
	}
	if cfg.JournalDir != "" {
		if _, err := journal.RecoverActive(cfg.JournalDir, cfg.RootDir); err != nil {
			return fmt.Errorf("merge: recover interrupted journal: %w", err)
		}
	}
	// Recheck under the mutation lock after journal replay. A reinstall
	// can replace the destination even without a separate predecessor.
	if err := vdb.RequireKnownEAPI(cfg.vdbPath()); err != nil {
		return fmt.Errorf("merge: %w", err)
	}
	if cfg.ReplacedVDBPath != "" && cfg.ReplacedVDBPath != cfg.vdbPath() {
		if err := vdb.RequireKnownEAPI(cfg.ReplacedVDBPath); err != nil {
			return fmt.Errorf("merge: %w", err)
		}
	}
	if err := cfg.checkSlotReplacement(); err != nil {
		return err
	}
	if cfg.OnStage != nil {
		cfg.OnStage("validate")
	}
	if err := cfg.validateLiveTargets(destDir); err != nil {
		return err
	}
	replaced := []string{cfg.vdbPath()}
	if cfg.ReplacedVDBPath != "" {
		replaced = append(replaced, cfg.ReplacedVDBPath)
	}
	aliases := make(directoryAliases)
	collisions, err := checkCollisions(destDir, cfg.VdbDir, replaced, cfg.RootDir, aliases)
	if err != nil {
		return fmt.Errorf("merge: ownership preflight: %w", err)
	}
	if err := cfg.checkPrefixTargets(aliases); err != nil {
		return err
	}
	if len(collisions) != 0 {
		return &ownershipConflict{reason: "merge: ownership preflight failed", details: collisions}
	}
	if cfg.OnStage != nil {
		cfg.OnStage("merge")
	}
	if cfg.OnSavedConfig != nil {
		cfg.trackSavedConfig()
	}
	if cfg.JournalDir == "" && cfg.Journal == nil {
		if err := merge(ctx, destDir, cfg, nil, aliases); err != nil {
			return err
		}
		if cfg.OnStage != nil {
			cfg.OnStage("finalize")
		}
		if cfg.AfterCommit != nil {
			if err := cfg.AfterCommit(); err != nil {
				return &PostCommitError{Err: err}
			}
		}
		return nil
	}
	j := cfg.Journal
	if j == nil {
		if filepath.Clean(cfg.RootDir) == string(filepath.Separator) && cfg.AllowLiveRoot {
			j, err = journal.BeginLiveRoot(cfg.JournalDir)
		} else {
			j, err = journal.Begin(cfg.JournalDir, cfg.RootDir)
		}
		if err != nil {
			return fmt.Errorf("merge: begin journal: %w", err)
		}
	} else {
		root, rootErr := filepath.Abs(cfg.RootDir)
		if rootErr != nil {
			return fmt.Errorf("merge: validate supplied journal root: %w", rootErr)
		}
		root = filepath.Clean(root)
		wantLive := root == string(filepath.Separator) && cfg.AllowLiveRoot
		if j.Status() != "active" || filepath.Clean(j.Root()) != root || j.LiveRoot() != wantLive {
			return fmt.Errorf("merge: supplied journal does not match active target root")
		}
	}
	if err := merge(ctx, destDir, cfg, j, aliases); err != nil {
		if rollbackErr := j.Rollback(); rollbackErr != nil {
			return &journal.RollbackError{Operation: "merge", Directory: j.Dir(), Cause: err, Err: rollbackErr}
		}
		return fmt.Errorf("%w (rolled back via %s)", err, j.Dir())
	}
	if cfg.OnStage != nil {
		cfg.OnStage("commit")
	}
	if err := j.CommitPackage(); err != nil {
		if rollbackErr := j.Rollback(); rollbackErr != nil {
			return fmt.Errorf("merge: commit journal %s: %v; rollback: %w", j.Dir(), err, rollbackErr)
		}
		return fmt.Errorf("merge: commit journal %s: %w", j.Dir(), err)
	}
	if cfg.OnStage != nil {
		cfg.OnStage("finalize")
	}
	if cfg.AfterCommit != nil {
		if err := cfg.AfterCommit(); err != nil {
			return &PostCommitError{Err: err}
		}
	}
	if err := j.ReleasePackagePayload(); err != nil && cfg.OnNotice != nil {
		cfg.OnNotice("WARN", fmt.Sprintf("Kept journal data in %q after commit (%v)", j.Dir(), err))
	}
	return nil
}

func validateLiveReplacementTargets(destDir, rootDir, vdbPath string) error {
	return validateLiveReplacementTargetsWithConfig(destDir, rootDir, vdbPath, nil, nil)
}

func validateLiveReplacementTargetsWithConfig(destDir, rootDir, vdbPath string, configProtect, configProtectMask []string, additional ...string) error {
	cfg := MergeConfig{RootDir: rootDir, ConfigProtect: configProtect, ConfigProtectMask: configProtectMask}
	return cfg.validateReplacementTargets(destDir, vdbPath, additional...)
}

func (cfg *MergeConfig) validateReplacementTargets(destDir, vdbPath string, additional ...string) error {
	rootDir := cfg.RootDir
	cfg.keepMarkers = nil
	var entries []contentsEntry
	var primary []contentsEntry
	for _, path := range append([]string{vdbPath}, additional...) {
		data, err := readInstalledFile(filepath.Join(path, "CONTENTS"))
		if err != nil {
			return fmt.Errorf("merge: read live replacement ownership: %w", err)
		}
		records, err := parseContents(string(data))
		if err != nil {
			return fmt.Errorf("merge: parse live replacement ownership: %w", err)
		}
		if path == vdbPath {
			primary, entries = records, records
		} else {
			entries = append(entries, records...)
		}
	}
	owned := make(map[string]bool, len(entries))
	for _, entry := range entries {
		lexical := filepath.Clean(entry.Path)
		owned[lexical] = true
		if canonical, err := canonicalLiveEntry(rootDir, lexical); err == nil {
			owned[canonical] = true
		}
	}
	return filepath.WalkDir(destDir, func(source string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(destDir, source)
		if err != nil || relative == "." {
			return err
		}
		target := filepath.Join(rootDir, relative)
		info, err := os.Lstat(target)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("merge: inspect live replacement target %s: %w", target, err)
		}
		if entry.IsDir() && info.Mode()&os.ModeSymlink != 0 {
			_, err := resolveDirectoryLink(rootDir, target)
			return err
		}
		if entry.IsDir() && info.IsDir() {
			return nil
		}
		canonical := string(filepath.Separator) + filepath.ToSlash(relative)
		if resolved, err := canonicalLiveEntry(rootDir, canonical); err == nil {
			canonical = resolved
		}
		if !owned[filepath.Clean(canonical)] {
			if protectedLivePath(rootDir, relative, cfg.ConfigProtect, cfg.ConfigProtectMask) && ownsPendingConfigUpdate(owned, canonical) {
				return nil
			}
			if generatedInfoDirectoryIndex(destDir, relative, entry, info) {
				return nil
			}
			if strings.HasPrefix(entry.Name(), ".keep_") && cfg.adoptKeepMarker(vdbPath, primary, relative, source, target, info) {
				return nil
			}
			return &ownershipConflict{reason: "merge: live replacement target is not owned by replaced package", details: []string{fmt.Sprintf("%s already exists and is not owned by the package being replaced", target)}}
		}
		return nil
	})
}

// Resolving a parent accounts for merged-/usr. The last component
// belongs to the entry itself, even if it links to another package's file.
func canonicalLiveEntry(root, path string) (string, error) {
	parent, err := canonicalLiveOwnershipPath(root, filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

func canonicalLiveOwnershipPath(rootDir, recorded string) (string, error) {
	_, target, err := replacementPath(rootDir, recorded)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	return filepath.Clean(contentsPathForRoot(rootDir, resolved)), nil
}

func ownsPendingConfigUpdate(owned map[string]bool, canonical string) bool {
	directory, base := filepath.Dir(filepath.Clean(canonical)), filepath.Base(canonical)
	prefix := filepath.Join(directory, "._cfg")
	suffix := "_" + base
	for path := range owned {
		cleaned := filepath.Clean(path)
		if filepath.Dir(cleaned) != directory {
			continue
		}
		name := filepath.Base(cleaned)
		if !strings.HasPrefix(cleaned, prefix) || !strings.HasSuffix(name, suffix) {
			continue
		}
		counter := strings.TrimSuffix(strings.TrimPrefix(name, "._cfg"), suffix)
		if len(counter) == 4 && counter[0] >= '0' && counter[0] <= '9' && counter[1] >= '0' && counter[1] <= '9' && counter[2] >= '0' && counter[2] <= '9' && counter[3] >= '0' && counter[3] <= '9' {
			return true
		}
	}
	return false
}

func generatedInfoDirectoryIndex(destDir, relative string, staged os.DirEntry, installed os.FileInfo) bool {
	name := filepath.Base(relative)
	if (name != "dir" && name != "dir.gz" && name != "dir.bz2" && name != "dir.xz" && name != "dir.zst") || filepath.Base(filepath.Dir(relative)) != "info" {
		return false
	}
	stagedInfo, err := staged.Info()
	if err != nil || !stagedInfo.Mode().IsRegular() || !installed.Mode().IsRegular() {
		return false
	}
	marker, err := os.Lstat(filepath.Join(destDir, filepath.Dir(relative), ".keepinfodir"))
	return err == nil && marker.Mode().IsRegular()
}

// validateLiveNewInstallTargets limits new installs to additive package state,
// including regular files handled by CONFIG_PROTECT. Existing directories may
// be shared. An identical symlink may be adopted because alternatives packages
// can stage a link already created by a
// provider's post-install lifecycle; no filesystem object is changed in that
// case. Other existing files, differing symlinks and special objects are
// refused, whether VDB-owned or local/unowned.
func validateLiveNewInstallTargets(destDir, rootDir string, configProtect, configProtectMask []string, eapi string) error {
	return filepath.WalkDir(destDir, func(source string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(destDir, source)
		if err != nil || relative == "." {
			return err
		}
		target := filepath.Join(rootDir, relative)
		info, err := os.Lstat(target)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("merge: inspect live canary target %s: %w", target, err)
		}
		if entry.IsDir() && info.Mode()&os.ModeSymlink != 0 {
			_, err := resolveDirectoryLink(rootDir, target)
			return err
		}
		if entry.IsDir() && info.IsDir() {
			return nil
		}
		// Match the merge path's regular-file protection exactly. Local
		// configuration remains in place; differing defaults go to ._cfg files.
		// A protected symlink remains in place, including a dangling link.
		if entry.Type().IsRegular() && (info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0) && protectedLivePath(rootDir, relative, configProtect, configProtectMask) {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 && info.Mode()&os.ModeSymlink != 0 {
			stagedLink, stagedErr := os.Readlink(source)
			installedLink, installedErr := os.Readlink(target)
			if stagedErr != nil {
				return fmt.Errorf("merge: read staged live canary symlink %s: %w", source, stagedErr)
			}
			if installedErr != nil {
				return fmt.Errorf("merge: read installed live canary symlink %s: %w", target, installedErr)
			}
			if imagepolicy.SymlinkTarget(destDir, stagedLink, eapi) == installedLink {
				return nil
			}
		}
		return &ownershipConflict{reason: "merge: new install refuses existing target", details: []string{fmt.Sprintf("%s already exists", target)}}
	})
}

func merge(ctx context.Context, destDir string, cfg MergeConfig, operation *journal.Journal, aliases directoryAliases) error {
	mergeTime := time.Now().Unix()
	vdbDir := cfg.vdbPath()
	// Snapshot both inventories before the new VDB overwrites the exact
	// CPV. Retire it first so the other predecessor still protects shared
	// files until its own removal.
	var old *replacementPayload
	type predecessor struct {
		config  MergeConfig
		payload *replacementPayload
	}
	var departures []predecessor
	if operation != nil && cfg.ReplacedVDBPath != "" {
		configs := []MergeConfig{cfg}
		if extra := cfg.SameCPV; extra != nil {
			exact := cfg
			exact.ReplacedVDBPath = vdbDir
			exact.BeforeReplacementRemoval = extra.BeforeRemoval
			exact.AfterReplacementRemoval = extra.AfterRemoval
			configs = []MergeConfig{exact, cfg}
		}
		for _, previous := range configs {
			var err error
			old, err = readReplacementPayload(previous)
			if err != nil {
				return err
			}
			departures = append(departures, predecessor{previous, old})
		}
	}
	if operation != nil {
		vdbExisted := false
		if _, err := os.Lstat(vdbDir); err == nil {
			vdbExisted = true
			if err := operation.RemoveTree(vdbDir); err != nil {
				return fmt.Errorf("merge: journal existing package database directory: %w", err)
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("merge: inspect package database directory %s: %w", vdbDir, err)
		}
		if vdbExisted {
			if err := operation.Capture(vdbDir); err != nil {
				return fmt.Errorf("merge: journal package database directory: %w", err)
			}
		} else if err := operation.CaptureAbsentTree(vdbDir); err != nil {
			return fmt.Errorf("merge: journal new package database subtree: %w", err)
		}
	}
	if err := os.MkdirAll(vdbDir, 0755); err != nil {
		return fmt.Errorf("merge: could not create package database directory %s: %w", vdbDir, err)
	}

	var lines []string
	recordedDirs := aliases.linkTargets()
	type installedHardlink struct {
		path string
		md5  string
	}
	hardlinks := make(map[[2]uint64]installedHardlink)
	type createdDirectory struct {
		path, source string
		info         os.FileInfo
	}
	var createdDirectories []createdDirectory
	var absentSubtreeRoots []string
	totalPaths := 0
	insideAbsentSubtree := func(path string) bool {
		path = filepath.Clean(path)
		for _, root := range absentSubtreeRoots {
			relative, err := filepath.Rel(root, path)
			if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
	if operation != nil {
		var capturePaths []string
		if err := filepath.WalkDir(destDir, func(srcPath string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			rel, err := filepath.Rel(destDir, srcPath)
			if err != nil || rel == "." || cfg.prefixParent(rel) {
				return err
			}
			totalPaths++
			targetPath := filepath.Join(cfg.RootDir, aliases.target(rel))
			if cfg.keepMarkers[rel] != nil || insideAbsentSubtree(targetPath) {
				return nil
			}
			info, statErr := os.Lstat(targetPath)
			if d.IsDir() && os.IsNotExist(statErr) {
				if err := operation.CaptureAbsentTree(targetPath); err != nil {
					return fmt.Errorf("merge: journal new subtree %s: %w", targetPath, err)
				}
				absentSubtreeRoots = append(absentSubtreeRoots, filepath.Clean(targetPath))
				return nil
			}
			if statErr != nil {
				if os.IsNotExist(statErr) {
					capturePaths = append(capturePaths, targetPath)
					return nil
				}
				// A non-directory target may be replaced by an earlier directory
				// entry in the mutation pass. Its parent preimage is already in
				// the batch; descendants retain conservative inline capture.
				if errors.Is(statErr, syscall.ENOTDIR) {
					return nil
				}
				return fmt.Errorf("merge: inspect preimage %s: %w", targetPath, statErr)
			}
			if d.Type().IsRegular() && aliases.protected(rel, cfg.ConfigProtect, cfg.ConfigProtectMask) {
				pending, compareErr := old.pendingConfig(cfg, srcPath, targetPath, info)
				if compareErr != nil {
					return compareErr
				}
				if pending {
					targetPath, err = nextProtectedPath(targetPath)
					if err != nil {
						return err
					}
				}
			}
			capturePaths = append(capturePaths, targetPath)
			return nil
		}); err != nil {
			return err
		}
		if err := operation.CaptureBatch(capturePaths); err != nil {
			return fmt.Errorf("merge: publish preimage batch: %w", err)
		}
		if cfg.AfterPreimageBatch != nil {
			if err := cfg.AfterPreimageBatch(); err != nil {
				return fmt.Errorf("merge: after preimage batch: %w", err)
			}
		}
	}
	processedPaths := 0
	lastProgress := time.Time{}

	err := filepath.WalkDir(destDir, func(srcPath string, d os.DirEntry, walkErr error) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if walkErr != nil {
			return walkErr
		}

		rel, err := filepath.Rel(destDir, srcPath)
		if err != nil {
			return err
		}
		if rel == "." || cfg.prefixParent(rel) {
			return nil
		}
		defer func() {
			processedPaths++
			if cfg.OnProgress != nil && (processedPaths == totalPaths || lastProgress.IsZero() || time.Since(lastProgress) >= time.Second) {
				cfg.OnProgress("merge", processedPaths, totalPaths)
				lastProgress = time.Now()
			}
		}()

		targetPath := filepath.Join(cfg.RootDir, aliases.target(rel))
		info, err := d.Info()
		if err != nil {
			return err
		}

		if err := validateImageType(rel, info.Mode()); err != nil {
			return err
		}
		if original := cfg.keepMarkers[rel]; original != nil {
			// No write or journal preimage for a marker adopted in place.
			live, err := os.Lstat(targetPath)
			if err != nil || !os.SameFile(original, live) || !cfg.sameKeepMarker(srcPath, targetPath, live) {
				return fmt.Errorf("merge: keepdir marker changed during replacement: %s", targetPath)
			}
			lines = append(lines, formatContentsObj(contentsPathForRoot(cfg.RootDir, targetPath), emptyObjectMD5, live.ModTime().Unix()))
			return nil
		}
		switch {
		case d.IsDir():
			targetInfo, inspectErr := os.Lstat(targetPath)
			created := os.IsNotExist(inspectErr)
			if inspectErr != nil && !created {
				return fmt.Errorf("merge: inspect target directory %s: %w", targetPath, inspectErr)
			}
			if !created && !targetInfo.IsDir() {
				if err := replaceNonDirectory(operation, targetPath); err != nil {
					return fmt.Errorf("merge: replace non-directory target %s: %w", targetPath, err)
				}
				created = true
			} else if operation != nil && !insideAbsentSubtree(targetPath) {
				if created {
					if err := operation.CaptureAbsentTree(targetPath); err != nil {
						return fmt.Errorf("merge: journal new subtree %s: %w", targetPath, err)
					}
					absentSubtreeRoots = append(absentSubtreeRoots, filepath.Clean(targetPath))
				} else if err := operation.Capture(targetPath); err != nil {
					return fmt.Errorf("merge: journal target %s: %w", targetPath, err)
				}
			}
			if err := os.MkdirAll(targetPath, info.Mode()); err != nil {
				return fmt.Errorf("merge: could not create directory %s: %w", targetPath, err)
			}
			// Portage applies the image directory's metadata even when the live
			// directory already exists. Service packages commonly rely on this
			// to repair account-created state directories during installation.
			createdDirectories = append(createdDirectories, createdDirectory{path: targetPath, source: srcPath, info: info})
			// Record descendants at their installed paths once, even when
			// the image supplies both names of a merged directory.
			dir := aliases.target(rel)
			if !recordedDirs[dir] {
				lines = append(lines, formatContentsDir(filepath.Join("/", dir)))
				if recordedDirs != nil {
					recordedDirs[dir] = true
				}
			}
			return nil

		case d.Type()&os.ModeSymlink != 0:
			targetOperation := operation
			if insideAbsentSubtree(targetPath) {
				targetOperation = nil
			}
			if err := prepareNonDirectoryTarget(targetOperation, targetPath); err != nil {
				return fmt.Errorf("merge: prepare symlink target %s: %w", targetPath, err)
			}
			linkTarget, err := os.Readlink(srcPath)
			if err != nil {
				return fmt.Errorf("merge: could not read symlink %s: %w", srcPath, err)
			}
			if rewritten := imagepolicy.SymlinkTarget(destDir, linkTarget, cfg.VDBMetadata["EAPI"]); rewritten != linkTarget {
				if cfg.OnNotice != nil {
					cfg.OnNotice("QA", fmt.Sprintf("Rewriting symlink %q from %q to %q", rel, linkTarget, rewritten))
				}
				linkTarget = rewritten
			}
			if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
				return fmt.Errorf("merge: could not create parent directory for symlink %s: %w", targetPath, err)
			}
			if err := os.Symlink(linkTarget, targetPath); err != nil {
				return fmt.Errorf("merge: could not create symlink %s: %w", targetPath, err)
			}
			if stat, ok := info.Sys().(*syscall.Stat_t); ok {
				if err := os.Lchown(targetPath, int(stat.Uid), int(stat.Gid)); err != nil {
					return fmt.Errorf("merge: preserve symlink ownership %s: %w", targetPath, err)
				}
			}
			if err := copyXattrs(srcPath, targetPath, true); err != nil {
				return fmt.Errorf("merge: preserve symlink xattrs %s: %w", targetPath, err)
			}
			if err := filemeta.SetTimes(targetPath, info.ModTime(), info.ModTime()); err != nil {
				return fmt.Errorf("merge: preserve symlink timestamp %s: %w", targetPath, err)
			}
			lines = append(lines, formatContentsSym(contentsPathForRoot(cfg.RootDir, targetPath), linkTarget, info.ModTime().Unix()))
			return nil

		default:
			if aliases.protected(rel, cfg.ConfigProtect, cfg.ConfigProtectMask) {
				if targetInfo, statErr := os.Lstat(targetPath); statErr == nil {
					pending, compareErr := old.pendingConfig(cfg, srcPath, targetPath, targetInfo)
					if compareErr != nil {
						return compareErr
					}
					if pending {
						if path, err := old.matchRecoveryUpdate(cfg, targetPath, srcPath); err != nil {
							return err
						} else if path != "" {
							st, err := os.Lstat(path)
							if err != nil {
								return err
							}
							sum, err := md5File(srcPath)
							if err != nil {
								return err
							}
							recorded := contentsPathForRoot(cfg.RootDir, path)
							lines = append(lines, formatContentsObj(recorded, sum, st.ModTime().Unix()))
							old.reused = append(old.reused, recorded)
							return nil
						}
						targetPath, err = nextProtectedPath(targetPath)
						if err != nil {
							return err
						}
					}
				} else if statErr != nil && !os.IsNotExist(statErr) {
					return statErr
				}
			}
			targetOperation := operation
			if insideAbsentSubtree(targetPath) {
				targetOperation = nil
			}
			if err := prepareNonDirectoryTarget(targetOperation, targetPath); err != nil {
				return fmt.Errorf("merge: prepare regular-file target %s: %w", targetPath, err)
			}
			if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
				return fmt.Errorf("merge: could not create parent directory for %s: %w", targetPath, err)
			}
			var md5sum string
			if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Nlink > 1 {
				key := [2]uint64{uint64(stat.Dev), stat.Ino}
				if installed, exists := hardlinks[key]; exists {
					md5sum, err = installLinkedFile(os.Link, installed.path, installed.md5, srcPath, targetPath, info, cfg.Builder)
				} else {
					md5sum, err = copyFile(srcPath, targetPath, info.Mode(), info.ModTime(), stat, cfg.Builder)
					if err == nil {
						hardlinks[key] = installedHardlink{path: targetPath, md5: md5sum}
					}
				}
			} else {
				stat, _ := info.Sys().(*syscall.Stat_t)
				md5sum, err = copyFile(srcPath, targetPath, info.Mode(), info.ModTime(), stat, cfg.Builder)
			}
			if err != nil {
				return fmt.Errorf("merge: could not copy %s into the filesystem: %w", srcPath, err)
			}
			cfg.savedConfig(targetPath, srcPath, info.Mode(), md5sum)
			lines = append(lines, formatContentsObj(contentsPathForRoot(cfg.RootDir, targetPath), md5sum, info.ModTime().Unix()))
			return nil
		}
	})

	if err != nil {
		return err
	}
	for index := len(createdDirectories) - 1; index >= 0; index-- {
		directory := createdDirectories[index]
		if stat, ok := directory.info.Sys().(*syscall.Stat_t); ok {
			uid, gid := cfg.Builder.Ownership(int(stat.Uid), int(stat.Gid))
			if err := os.Chown(directory.path, uid, gid); err != nil {
				return fmt.Errorf("merge: preserve directory ownership %s: %w", directory.path, err)
			}
		}
		mode := directory.info.Mode()
		cfg.savedConfig(directory.path, directory.source, mode, "")
		if err := os.Chmod(directory.path, mode.Perm()|mode&os.ModeSetuid|mode&os.ModeSetgid|mode&os.ModeSticky); err != nil {
			return fmt.Errorf("merge: preserve directory mode %s: %w", directory.path, err)
		}
		if err := copyXattrs(directory.source, directory.path, false); err != nil {
			return fmt.Errorf("merge: preserve directory xattrs %s: %w", directory.path, err)
		}
		if err := filemeta.SetTimes(directory.path, directory.info.ModTime(), directory.info.ModTime()); err != nil {
			return fmt.Errorf("merge: preserve directory timestamp %s: %w", directory.path, err)
		}
	}

	contentsPath := filepath.Join(vdbDir, "CONTENTS")
	if operation != nil {
		if err := operation.Capture(contentsPath); err != nil {
			return fmt.Errorf("merge: journal package file list: %w", err)
		}
	}
	contents := []byte(nil)
	if len(lines) != 0 {
		contents = []byte(strings.Join(lines, "\n") + "\n")
	}
	if err := os.WriteFile(contentsPath, contents, 0644); err != nil {
		return fmt.Errorf("merge: could not write package file list: %w", err)
	}

	envContent := fmt.Sprintf("MERGE_DATE=%d\n", mergeTime)
	envPath := filepath.Join(vdbDir, envSuffix)
	if operation != nil {
		if err := operation.Capture(envPath); err != nil {
			return fmt.Errorf("merge: journal package environment: %w", err)
		}
	}
	if err := os.WriteFile(envPath, []byte(envContent), 0644); err != nil {
		return fmt.Errorf("merge: could not write package environment data: %w", err)
	}
	if len(cfg.Environment) != 0 {
		compressedPath := filepath.Join(vdbDir, "environment.bz2")
		if operation != nil {
			if err := operation.Capture(compressedPath); err != nil {
				return fmt.Errorf("merge: journal compressed package environment: %w", err)
			}
		}
		output, err := os.OpenFile(compressedPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return fmt.Errorf("merge: create compressed package environment: %w", err)
		}
		compressor, err := bzip2.NewWriter(output, nil)
		if err != nil {
			output.Close()
			return fmt.Errorf("merge: initialize compressed package environment: %w", err)
		}
		if _, err := compressor.Write(cfg.Environment); err != nil {
			compressor.Close()
			output.Close()
			return fmt.Errorf("merge: compress package environment: %w", err)
		}
		if err := compressor.Close(); err != nil {
			output.Close()
			return fmt.Errorf("merge: finalize compressed package environment: %w", err)
		}
		if err := output.Sync(); err != nil {
			output.Close()
			return fmt.Errorf("merge: sync compressed package environment: %w", err)
		}
		if err := output.Close(); err != nil {
			return fmt.Errorf("merge: close compressed package environment: %w", err)
		}
	}
	metadata := make(map[string]string, len(cfg.VDBMetadata)+2)
	for name, value := range cfg.VDBMetadata {
		metadata[name] = value
	}
	if !cfg.RestoreVDB {
		needed, neededELF2, err := nativeNeededMetadata(destDir)
		if err != nil {
			return fmt.Errorf("merge: generate native ELF dependency metadata: %w", err)
		}
		if needed != "" {
			metadata["NEEDED"] = needed
			metadata["NEEDED.ELF.2"] = neededELF2
		}
	}
	if _, exists := metadata["BUILD_TIME"]; !exists {
		metadata["BUILD_TIME"] = strconv.FormatInt(mergeTime, 10)
	}
	if _, exists := metadata["COUNTER"]; !exists {
		if err := cfg.checkStateFile("var/cache/edb/counter"); err != nil {
			return err
		}
		counter, err := allocateVDBCounter(operation, cfg.effectiveRoot())
		if err != nil {
			return fmt.Errorf("merge: allocate VDB counter: %w", err)
		}
		metadata["COUNTER"] = strconv.FormatInt(counter, 10)
	}
	metadataNames := make([]string, 0, len(metadata))
	for name := range metadata {
		if !validVDBMetadataName(name) {
			return fmt.Errorf("merge: unsafe VDB metadata name %q", name)
		}
		metadataNames = append(metadataNames, name)
	}
	sort.Strings(metadataNames)
	for _, name := range metadataNames {
		path := filepath.Join(vdbDir, name)
		if operation != nil {
			if err := operation.Capture(path); err != nil {
				return fmt.Errorf("merge: journal VDB metadata %s: %w", name, err)
			}
		}
		value := metadata[name]
		if _, saved := cfg.VDBMetadata[name]; (!cfg.RestoreVDB || !saved) && !strings.HasSuffix(value, "\n") {
			value += "\n"
		}
		if err := os.WriteFile(path, []byte(value), 0o644); err != nil {
			return fmt.Errorf("merge: write VDB metadata %s: %w", name, err)
		}
	}
	for _, departure := range departures {
		cfg, old := departure.config, departure.payload
		if cfg.BeforeReplacementRemoval != nil {
			if err := cfg.BeforeReplacementRemoval(); err != nil {
				return fmt.Errorf("merge: replacement pre-removal lifecycle: %w", err)
			}
		}
		if err := old.removeObsolete(operation, destDir, vdbDir, cfg); err != nil {
			return err
		}
		if filepath.Clean(cfg.ReplacedVDBPath) != filepath.Clean(vdbDir) {
			if err := operation.RemoveTree(cfg.ReplacedVDBPath); err != nil {
				return fmt.Errorf("merge: remove replaced package database entry: %w", err)
			}
		}
		if cfg.AfterReplacementRemoval != nil {
			if err := cfg.AfterReplacementRemoval(); err != nil {
				return fmt.Errorf("merge: replacement post-removal lifecycle: %w", err)
			}
		}
	}
	if operation != nil && cfg.PreserveLibs {
		if err := prunePreservedRegistry(operation, cfg); err != nil {
			return err
		}
	}
	if operation != nil && cfg.BeforeCommit != nil {
		if err := cfg.BeforeCommit(); err != nil {
			return fmt.Errorf("merge: pre-commit lifecycle: %w", err)
		}
	}
	if operation != nil {
		if cfg.OnStage != nil {
			cfg.OnStage("sync")
		}
		if err := syncFilesystems(cfg.RootDir, cfg.VdbDir); err != nil {
			return fmt.Errorf("merge: sync transaction payload: %w", err)
		}
		if cfg.AfterPayloadSync != nil {
			if err := cfg.AfterPayloadSync(); err != nil {
				return fmt.Errorf("merge: after payload sync: %w", err)
			}
		}
	}

	return nil
}

func syncFilesystems(paths ...string) error {
	seen := make(map[uint64]bool)
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("stat %s has no device identity", path)
		}
		device := uint64(stat.Dev)
		if seen[device] {
			continue
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		syncErr := unix.Syncfs(int(file.Fd()))
		closeErr := file.Close()
		if syncErr != nil {
			return syncErr
		}
		if closeErr != nil {
			return closeErr
		}
		seen[device] = true
	}
	return nil
}

func prepareNonDirectoryTarget(operation *journal.Journal, target string) error {
	info, err := os.Lstat(target)
	if os.IsNotExist(err) {
		if operation != nil {
			return operation.Capture(target)
		}
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() && !isEmptyDir(target) {
		return fmt.Errorf("refusing to replace non-empty local directory")
	}
	if operation != nil {
		return operation.RemoveTree(target)
	}
	return os.Remove(target)
}

func replaceNonDirectory(operation *journal.Journal, target string) error {
	if operation != nil {
		return operation.RemoveTree(target)
	}
	return os.Remove(target)
}

func protectedPath(relative string, protect, mask []string) bool {
	return configprotect.Matches(relative, protect, mask)
}

// The journal and the merge must choose the same object. Never read
// through a local symlink to compare it with an incoming regular file.
func (old *replacementPayload) pendingConfig(cfg MergeConfig, source, target string, info os.FileInfo) (bool, error) {
	if info.Mode()&os.ModeSymlink != 0 {
		return true, nil
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	same, err := sameRegularFile(source, target)
	if err != nil || same {
		return false, err
	}
	return !old.unmodifiedConfig(cfg, target), nil
}

// During recovery only, the installed package's recorded digest distinguishes
// an unchanged default from a configuration edited after the backup.
func (old *replacementPayload) unmodifiedConfig(cfg MergeConfig, target string) bool {
	if !cfg.RestoreVDB || old == nil {
		return false
	}
	recorded := contentsPathForRoot(cfg.RootDir, target)
	for _, entry := range old.entries {
		if entry.Type == "obj" && entry.Path == recorded {
			sum, err := md5File(target)
			return err == nil && entry.MD5 == sum
		}
	}
	return false
}

// Repeating recovery may reuse its own pending update. For a normal
// merge PMS 13.3.3 requires the next free name even for identical bytes.
func (old *replacementPayload) matchRecoveryUpdate(cfg MergeConfig, target, src string) (string, error) {
	if !cfg.RestoreVDB || old == nil {
		return "", nil
	}
	dir, name := filepath.Split(target)
	prefix := filepath.Join(dir, "._cfg")
	suffix := "_" + name
	for _, entry := range old.entries {
		if entry.Type != "obj" || !strings.Contains(entry.Path, "/._cfg") {
			continue
		}
		path := filepath.Join(cfg.RootDir, entry.Path)
		if len(path) != len(prefix)+4+len(suffix) || !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
			continue
		}
		if strings.Trim(path[len(prefix):len(prefix)+4], "0123456789") != "" {
			continue
		}
		st, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !st.Mode().IsRegular() {
			continue
		}
		same, err := sameRegularFile(src, path)
		if err != nil {
			return "", err
		}
		if same {
			return path, nil
		}
	}
	return "", nil
}

func nextProtectedPath(target string) (string, error) {
	directory, base := filepath.Dir(target), filepath.Base(target)
	for index := 0; index <= 9999; index++ {
		candidate := filepath.Join(directory, fmt.Sprintf("._cfg%04d_%s", index, base))
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("merge: no CONFIG_PROTECT update name available for %s", target)
}

// Compare exact bytes in bounded space, including a short final block.
// Both descriptors must reach EOF. Never count a read error as a match.
func sameRegularFile(left, right string) (bool, error) {
	a, ai, err := openRegular(left)
	if err != nil {
		return false, err
	}
	defer a.Close()
	b, bi, err := openRegular(right)
	if err != nil {
		return false, err
	}
	defer b.Close()
	if ai.Size() != bi.Size() {
		return false, nil
	}
	var x, y [32 * 1024]byte
	for off := int64(0); ; off += int64(len(x)) {
		n, ae := a.ReadAt(x[:], off)
		if ae != nil && ae != io.EOF {
			return false, ae
		}
		m, be := b.ReadAt(y[:], off)
		if be != nil && be != io.EOF {
			return false, be
		}
		if n != m || !bytes.Equal(x[:n], y[:m]) {
			return false, nil
		}
		if ae == io.EOF {
			return be == io.EOF && off+int64(n) == ai.Size(), nil
		}
	}
}

func validVDBMetadataName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return false
	}
	for _, r := range name {
		if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '.' || r == '+' || r == '-') {
			return false
		}
	}
	return true
}

func allocateVDBCounter(operation *journal.Journal, root string) (int64, error) {
	counterPath := filepath.Join(root, "var", "cache", "edb", "counter")
	current := int64(0)
	data, err := os.ReadFile(counterPath)
	if err == nil {
		value := strings.TrimSpace(string(data))
		current, err = strconv.ParseInt(value, 10, 64)
		if err != nil || current < 0 {
			return 0, fmt.Errorf("invalid counter %q", value)
		}
	} else if !os.IsNotExist(err) {
		return 0, err
	}
	if err := ensureJournaledParent(operation, root, counterPath); err != nil {
		return 0, err
	}
	if operation != nil {
		if err := operation.Capture(counterPath); err != nil {
			return 0, err
		}
	}
	next := current + 1
	if err := os.WriteFile(counterPath, []byte(strconv.FormatInt(next, 10)), 0o644); err != nil {
		return 0, err
	}
	return next, nil
}

func ensureJournaledParent(operation *journal.Journal, root, target string) error {
	parent := filepath.Dir(target)
	var missing []string
	for path := parent; path != filepath.Clean(root); path = filepath.Dir(path) {
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			missing = append(missing, path)
			continue
		} else if err != nil {
			return err
		}
		break
	}
	for index := len(missing) - 1; index >= 0; index-- {
		if operation != nil {
			if err := operation.Capture(missing[index]); err != nil {
				return err
			}
		}
		if err := os.Mkdir(missing[index], 0o755); err != nil && !os.IsExist(err) {
			return err
		}
	}
	return nil
}

// Keep the predecessor's ownership and SONAME records before a reinstall
// rewrites the very same VDB directory.
type replacementPayload struct {
	entries   []contentsEntry
	reused    []string
	providers map[string]string
}

func readReplacementPayload(cfg MergeConfig) (*replacementPayload, error) {
	oldVDB := cfg.ReplacedVDBPath
	data, err := readInstalledFile(filepath.Join(oldVDB, "CONTENTS"))
	if err != nil {
		return nil, fmt.Errorf("merge: read replaced CONTENTS: %w", err)
	}
	entries, err := parseContents(string(data))
	if err != nil {
		return nil, fmt.Errorf("merge: parse replaced CONTENTS: %w", err)
	}
	for _, entry := range entries {
		if err := cfg.checkRecordedPath(entry.Path); err != nil {
			return nil, err
		}
	}
	old := &replacementPayload{entries: entries}
	if cfg.PreserveLibs {
		old.providers, err = neededProviders(filepath.Join(oldVDB, "NEEDED.ELF.2"))
		if err != nil {
			return nil, fmt.Errorf("merge: read replaced providers: %w", err)
		}
	}
	return old, nil
}

func (old *replacementPayload) removeObsolete(operation *journal.Journal, destDir, newVDB string, cfg MergeConfig) error {
	entries, oldVDB := old.entries, cfg.ReplacedVDBPath
	if len(entries) == 0 {
		return nil
	}
	newPaths, err := gatherDestFiles(destDir)
	if err != nil {
		return err
	}
	newPaths = append(newPaths, old.reused...)
	retained := make(map[string]bool, len(newPaths))
	for _, path := range newPaths {
		retained[filepath.Clean(path)] = true
	}
	// Identical payload layouts are common on rebuilds. Avoid resolving
	// ancestors and rescanning system ownership when every path is retained.
	if !slices.ContainsFunc(entries, func(entry contentsEntry) bool {
		return !retained[filepath.Clean(entry.Path)]
	}) {
		return nil
	}

	// Resolve merged-/usr aliases, but keep the final component. An obsolete
	// symlink and the still-installed file it points to are separate objects.
	ownershipPath := liveEntryKeys(cfg.RootDir)
	for _, path := range newPaths {
		retained[ownershipPath(path)] = true
	}
	retainLinkedDirectories(cfg.RootDir, entries, retained)
	otherOwners, err := ownershipExcluding(cfg.RootDir, cfg.VdbDir, recordedPaths(entries), oldVDB, newVDB)
	if err != nil {
		return fmt.Errorf("merge: scan replacement ownership: %w", err)
	}
	preservedPaths := make(map[string]bool)
	if cfg.PreserveLibs {
		preservedPaths, err = requiredPreservedPaths(cfg.RootDir, cfg.VdbDir, oldVDB, newVDB, entries, old.providers)
		if err != nil {
			return fmt.Errorf("merge: select preserved libraries: %w", err)
		}
	}
	sort.SliceStable(entries, func(i, k int) bool {
		return strings.Count(filepath.Clean(entries[i].Path), string(filepath.Separator)) > strings.Count(filepath.Clean(entries[k].Path), string(filepath.Separator))
	})
	for _, entry := range entries {
		canonical, target, err := replacementPath(cfg.RootDir, entry.Path)
		if err != nil {
			return err
		}
		key := ownershipPath(canonical)
		if retained[key] || otherOwners[canonical] || otherOwners[key] || preservedPaths[canonical] || preservedPaths[key] {
			continue
		}
		removed, err := removeRecordedObject(operation, target, entry)
		if err != nil {
			return fmt.Errorf("merge: remove obsolete path %s: %w", target, err)
		}
		if removed && (entry.Type == "obj" || entry.Type == "dir") {
			cfg.savedConfig(target, "", 0, "")
		}
	}
	if len(preservedPaths) != 0 {
		if err := updatePreservedRegistry(operation, cfg, newVDB, preservedPaths); err != nil {
			return err
		}
	}
	return nil
}

func requiredPreservedPaths(root, vdbRoot, oldVDB, newVDB string, entries []contentsEntry, oldProvided map[string]string) (map[string]bool, error) {
	// Installed linkage metadata can be missing or stale (notably for packages
	// merged by older package managers). Inspect the actual obsolete ELF
	// objects before deleting them so preserve-libs never depends solely on
	// provider metadata being complete.
	for _, entry := range entries {
		if entry.Type != "obj" {
			continue
		}
		canonical := filepath.Clean(entry.Path)
		fullPath := filepath.Join(root, strings.TrimPrefix(canonical, string(filepath.Separator)))
		if soname := elfSONAME(fullPath); soname != "" {
			oldProvided[soname] = canonical
		}
	}
	newProvided, err := neededProviders(filepath.Join(newVDB, "NEEDED.ELF.2"))
	if err != nil {
		return nil, err
	}
	needed, err := installedNeeds(vdbRoot, oldVDB, newVDB)
	if err != nil {
		return nil, err
	}
	preserved := make(map[string]bool)
	for soname, providerPath := range oldProvided {
		if !needed[soname] || newProvided[soname] != "" {
			continue
		}
		providerPath = filepath.Clean(providerPath)
		preserved[providerPath] = true
		providerDir := filepath.Dir(providerPath)
		for _, entry := range entries {
			candidate := filepath.Clean(entry.Path)
			if entry.Type == "sym" && filepath.Dir(candidate) == providerDir {
				base := filepath.Base(candidate)
				// Preserve the runtime SONAME link, never the unversioned
				// development link. The latter must continue to select the new
				// provider ABI after the upgrade.
				if base == soname {
					preserved[candidate] = true
				}
			}
		}
	}
	return preserved, nil
}

func updatePreservedRegistry(operation *journal.Journal, cfg MergeConfig, ownerVDB string, paths map[string]bool) error {
	if err := cfg.checkStateFile("var/lib/portage/preserved_libs_registry"); err != nil {
		return err
	}
	registryPath := filepath.Join(cfg.effectiveRoot(), "var/lib/portage/preserved_libs_registry")
	records := make(map[string][]json.RawMessage)
	if data, err := readInstalledFile(registryPath); err == nil && len(strings.TrimSpace(string(data))) != 0 {
		if err := json.Unmarshal(data, &records); err != nil {
			return fmt.Errorf("merge: parse preserved library registry: %w", err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	ownerCPV, err := filepath.Rel(cfg.VdbDir, ownerVDB)
	if err != nil || strings.HasPrefix(ownerCPV, "..") {
		return fmt.Errorf("merge: invalid preserved library owner %s", ownerVDB)
	}
	slotData, err := os.ReadFile(filepath.Join(ownerVDB, "SLOT"))
	if err != nil {
		return err
	}
	counterData, err := os.ReadFile(filepath.Join(ownerVDB, "COUNTER"))
	if err != nil {
		return err
	}
	registered := make([]string, 0, len(paths))
	for path := range paths {
		registered = append(registered, filepath.ToSlash(path))
	}
	sort.Strings(registered)
	ownerJSON, _ := json.Marshal(filepath.ToSlash(ownerCPV))
	counterJSON, _ := json.Marshal(strings.TrimSpace(string(counterData)))
	pathsJSON, _ := json.Marshal(registered)
	key := cfg.Category + "/" + cfg.Package + ":" + strings.SplitN(strings.TrimSpace(string(slotData)), "/", 2)[0]
	records[key] = []json.RawMessage{ownerJSON, counterJSON, pathsJSON}
	// Portage transfers ownership of preserved objects to the new provider's
	// VDB entry. Without these CONTENTS records, later collision checks and the
	// final preserved-library prune cannot safely distinguish them from
	// unowned filesystem debris.
	contentsPath := filepath.Join(ownerVDB, "CONTENTS")
	contentsData, err := readInstalledFile(contentsPath)
	if err != nil {
		return err
	}
	owned := make(map[string]bool)
	for _, entry := range strings.Split(string(contentsData), "\n") {
		fields := strings.Fields(entry)
		if len(fields) >= 2 {
			owned[filepath.Clean(fields[1])] = true
		}
	}
	lines := strings.Split(strings.TrimSuffix(string(contentsData), "\n"), "\n")
	for _, registeredPath := range registered {
		canonical := filepath.Clean(registeredPath)
		if owned[canonical] {
			continue
		}
		fullPath := filepath.Join(cfg.RootDir, strings.TrimPrefix(canonical, string(filepath.Separator)))
		info, statErr := os.Lstat(fullPath)
		if statErr != nil {
			return statErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, readErr := os.Readlink(fullPath)
			if readErr != nil {
				return readErr
			}
			lines = append(lines, formatContentsSym(canonical, target, info.ModTime().Unix()))
		} else if info.Mode().IsRegular() {
			sum, hashErr := md5File(fullPath)
			if hashErr != nil {
				return hashErr
			}
			lines = append(lines, formatContentsObj(canonical, sum, info.ModTime().Unix()))
		}
	}
	if err := operation.Capture(contentsPath); err != nil {
		return err
	}
	if err := os.WriteFile(contentsPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	data, err := json.MarshalIndent(records, "", "\t")
	if err != nil {
		return err
	}
	if err := ensureJournaledParent(operation, cfg.RootDir, registryPath); err != nil {
		return err
	}
	if operation != nil {
		if err := operation.Capture(registryPath); err != nil {
			return err
		}
	}
	if err := os.WriteFile(registryPath, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return nil
}

func prunePreservedRegistry(operation *journal.Journal, cfg MergeConfig) error {
	if err := cfg.checkStateFile("var/lib/portage/preserved_libs_registry"); err != nil {
		return err
	}
	registryPath := filepath.Join(cfg.effectiveRoot(), "var/lib/portage/preserved_libs_registry")
	data, err := readInstalledFile(registryPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	records := make(map[string][]json.RawMessage)
	if err := json.Unmarshal(data, &records); err != nil {
		return fmt.Errorf("merge: parse preserved library registry: %w", err)
	}
	if len(records) == 0 {
		return nil
	}
	needed, err := installedNeeds(cfg.VdbDir)
	if err != nil {
		return err
	}
	changed := false
	for key, record := range records {
		if len(record) != 3 {
			continue
		}
		var paths []string
		var recordedOwner string
		if err := json.Unmarshal(record[0], &recordedOwner); err != nil || json.Unmarshal(record[2], &paths) != nil {
			continue
		}
		registeredRegular := make(map[string]bool)
		for _, registered := range paths {
			if err := cfg.checkRecordedPath(registered); err != nil {
				return err
			}
			canonical := filepath.Clean(registered)
			fullPath := filepath.Join(cfg.RootDir, strings.TrimPrefix(canonical, string(filepath.Separator)))
			if info, statErr := os.Lstat(fullPath); statErr == nil && info.Mode().IsRegular() {
				registeredRegular[canonical] = true
			}
		}
		required := false
		// Registry records can contain symlinks that were part of the old ABI
		// chain.  A later provider merge may retarget an unversioned link to the
		// new ABI without rewriting the old registry record.  Following that
		// link here would make a needed current SONAME keep an unrelated old
		// preserved object forever. Only regular preserved ELF objects and links
		// that still point to those objects decide whether the record is needed.
		for _, registered := range paths {
			canonical := filepath.Clean(registered)
			fullPath := filepath.Join(cfg.RootDir, strings.TrimPrefix(canonical, string(filepath.Separator)))
			info, statErr := os.Lstat(fullPath)
			if statErr != nil {
				continue
			}
			if info.Mode()&os.ModeSymlink != 0 {
				target, readErr := os.Readlink(fullPath)
				if readErr != nil {
					continue
				}
				if !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(canonical), target)
				}
				if !registeredRegular[filepath.Clean(target)] {
					continue
				}
			} else if !info.Mode().IsRegular() {
				continue
			}
			soname := filepath.Base(registered)
			if inspected := elfSONAME(fullPath); inspected != "" {
				soname = inspected
			}
			if needed[soname] {
				required = true
				break
			}
		}
		if required {
			continue
		}
		ownerVDB := filepath.Join(cfg.VdbDir, filepath.FromSlash(recordedOwner))
		otherOwners, err := ownershipExcluding(cfg.RootDir, cfg.VdbDir, paths, ownerVDB)
		if err != nil {
			return err
		}
		removableRegular := make(map[string]bool)
		for _, registered := range paths {
			canonical := filepath.Clean(registered)
			if otherOwners[canonical] {
				continue
			}
			fullPath := filepath.Join(cfg.RootDir, strings.TrimPrefix(canonical, string(filepath.Separator)))
			if info, statErr := os.Lstat(fullPath); statErr == nil && info.Mode().IsRegular() {
				removableRegular[canonical] = true
			} else if statErr != nil && !os.IsNotExist(statErr) {
				return statErr
			}
		}
		removed := make(map[string]bool)
		for _, registered := range paths {
			canonical := filepath.Clean(registered)
			if otherOwners[canonical] {
				continue
			}
			fullPath := filepath.Join(cfg.RootDir, strings.TrimPrefix(canonical, string(filepath.Separator)))
			if _, err := os.Lstat(fullPath); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return err
			}
			info, err := os.Lstat(fullPath)
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				target, err := os.Readlink(fullPath)
				if err != nil {
					return err
				}
				if !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(canonical), target)
				}
				if !removableRegular[filepath.Clean(target)] {
					// This link now selects the current ABI and is no longer a
					// preserved object, despite its stale registry membership.
					continue
				}
			} else if !info.Mode().IsRegular() {
				continue
			}
			if err := operation.Capture(fullPath); err != nil {
				return err
			}
			if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
				return err
			}
			removed[canonical] = true
		}
		if len(removed) != 0 {
			contentsPath := filepath.Join(ownerVDB, "CONTENTS")
			ownerContents, readErr := readInstalledFile(contentsPath)
			if readErr == nil {
				var retainedLines []string
				for line := range strings.SplitSeq(string(ownerContents), "\n") {
					entry, ok := contents.ParseLine(line)
					if ok && removed[filepath.Clean(entry.Path)] {
						continue
					}
					if line != "" {
						retainedLines = append(retainedLines, line)
					}
				}
				if err := operation.Capture(contentsPath); err != nil {
					return err
				}
				if err := os.WriteFile(contentsPath, []byte(strings.Join(retainedLines, "\n")+"\n"), 0o644); err != nil {
					return err
				}
			} else if !os.IsNotExist(readErr) {
				return readErr
			}
		}
		delete(records, key)
		changed = true
	}
	if !changed {
		return nil
	}
	encoded, err := json.MarshalIndent(records, "", "\t")
	if err != nil {
		return err
	}
	if err := operation.Capture(registryPath); err != nil {
		return err
	}
	return os.WriteFile(registryPath, append(encoded, '\n'), 0o644)
}

func replacementPath(root, recorded string) (string, string, error) {
	if !filepath.IsAbs(recorded) {
		return "", "", fmt.Errorf("merge: unsafe relative CONTENTS path %q", recorded)
	}
	cleaned := filepath.Clean(recorded)
	if relative, err := filepath.Rel(filepath.Clean(root), cleaned); err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return filepath.Join(string(filepath.Separator), relative), cleaned, nil
	}
	canonical := filepath.Join(string(filepath.Separator), strings.TrimPrefix(cleaned, string(filepath.Separator)))
	return canonical, filepath.Join(root, strings.TrimPrefix(canonical, string(filepath.Separator))), nil
}

func contentsPathForRoot(root, target string) string {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return filepath.Clean(target)
	}
	return filepath.Join(string(filepath.Separator), relative)
}

// Unmerge is retained for source compatibility, but removal now requires an
// explicit ROOT so a Portage CONTENTS path such as /usr/bin/foo can never be
// confused with a host-root path.
func Unmerge(ctx context.Context, pkgPath string) error {
	return fmt.Errorf("unmerge: explicit root and journal are required for %s", pkgPath)
}

// UnmergeConfig identifies the package state removed in one transaction.
type UnmergeConfig struct {
	EPrefix        string
	RootDir        string
	VDBDir         string
	PackagePath    string
	JournalDir     string
	BeforeRemoval  func() error
	AfterRemoval   func() error
	BeforeCommit   func() error
	AfterCommit    func() error
	AllowLiveRoot  bool
	ValidateLocked func() error
	VDBLockHeld    bool // caller owns the operation-wide Portage VDB lock
}

// UnmergeAt transactionally removes one VDB entry and its exclusively-owned
// payload from rootDir. On any failure the payload and VDB entry are restored.
func UnmergeAt(ctx context.Context, rootDir, vdbRoot, pkgPath, journalDir string) error {
	return UnmergeWithConfig(ctx, UnmergeConfig{RootDir: rootDir, VDBDir: vdbRoot, PackagePath: pkgPath, JournalDir: journalDir})
}

// UnmergeWithConfig is the configurable transactional removal entry point.
func UnmergeWithConfig(ctx context.Context, cfg UnmergeConfig) (returnErr error) {
	if cfg.JournalDir == "" {
		return fmt.Errorf("unmerge: journal directory is required")
	}
	rootDir, vdbRoot, pkgPath, journalDir := cfg.RootDir, cfg.VDBDir, cfg.PackagePath, cfg.JournalDir
	prefix, err := eprefix.Normalize(cfg.EPrefix)
	if err != nil {
		return err
	}
	if err := eprefix.CheckDatabase(rootDir, prefix, vdbRoot); err != nil {
		return err
	}
	scope := MergeConfig{RootDir: rootDir, VdbDir: vdbRoot, EPrefix: prefix}
	if !cfg.VDBLockHeld {
		lock, err := oplock.TryAcquireVDB(vdbRoot)
		if err != nil {
			return fmt.Errorf("unmerge: %w", err)
		}
		defer func() {
			if releaseErr := lock.Release(); releaseErr != nil && returnErr == nil {
				returnErr = fmt.Errorf("unmerge: %w", releaseErr)
			}
		}()
	}
	if _, err := journal.RecoverActive(journalDir, rootDir); err != nil {
		return fmt.Errorf("unmerge: recover interrupted journal: %w", err)
	}
	if cfg.ValidateLocked != nil {
		if err := cfg.ValidateLocked(); err != nil {
			return fmt.Errorf("unmerge: locked state validation: %w", err)
		}
	}
	if err := eprefix.CheckRecord(rootDir, prefix, pkgPath); err != nil {
		return err
	}
	if err := vdb.RequireKnownEAPI(pkgPath); err != nil {
		return fmt.Errorf("unmerge: %w", err)
	}
	entries, err := scope.removalEntries(pkgPath)
	if err != nil {
		return err
	}
	otherOwners, err := ownershipExcluding(rootDir, vdbRoot, recordedPaths(entries), pkgPath)
	if err != nil {
		return fmt.Errorf("unmerge: scan ownership: %w", err)
	}
	var operation *journal.Journal
	if filepath.Clean(rootDir) == string(filepath.Separator) && cfg.AllowLiveRoot {
		operation, err = journal.BeginLiveRoot(journalDir)
	} else {
		operation, err = journal.Begin(journalDir, rootDir)
	}
	if err != nil {
		return fmt.Errorf("unmerge: begin journal: %w", err)
	}
	rollback := func(cause error) error {
		if rollbackErr := operation.Rollback(); rollbackErr != nil {
			return &journal.RollbackError{Operation: "unmerge", Directory: operation.Dir(), Cause: cause, Err: rollbackErr}
		}
		return fmt.Errorf("%w (rolled back via %s)", cause, operation.Dir())
	}
	if cfg.BeforeRemoval != nil {
		if err := cfg.BeforeRemoval(); err != nil {
			return rollback(fmt.Errorf("unmerge: pre-removal lifecycle: %w", err))
		}
	}
	linkedDirs := make(map[string]bool)
	retainLinkedDirectories(rootDir, entries, linkedDirs)
	sort.SliceStable(entries, func(i, k int) bool {
		return strings.Count(filepath.Clean(entries[i].Path), string(filepath.Separator)) > strings.Count(filepath.Clean(entries[k].Path), string(filepath.Separator))
	})
	for _, entry := range entries {
		select {
		case <-ctx.Done():
			return rollback(ctx.Err())
		default:
		}
		canonical, path, pathErr := replacementPath(rootDir, entry.Path)
		if pathErr != nil {
			return rollback(fmt.Errorf("unmerge: %w", pathErr))
		}
		if entry.Type == "dir" && linkedDirs[canonical] || otherOwners[canonical] {
			continue
		}
		if err := removeRecordedPath(operation, path, entry); err != nil {
			return rollback(fmt.Errorf("unmerge: remove %s: %w", path, err))
		}
	}
	if err := operation.RemoveTree(pkgPath); err != nil {
		return rollback(fmt.Errorf("unmerge: remove package database directory: %w", err))
	}
	if cfg.AfterRemoval != nil {
		if err := cfg.AfterRemoval(); err != nil {
			return rollback(fmt.Errorf("unmerge: post-removal lifecycle: %w", err))
		}
	}
	if err := prunePreservedRegistry(operation, scope); err != nil {
		return rollback(fmt.Errorf("unmerge: prune preserved libraries: %w", err))
	}
	if cfg.BeforeCommit != nil {
		if err := cfg.BeforeCommit(); err != nil {
			return rollback(fmt.Errorf("unmerge: pre-commit: %w", err))
		}
	}
	if err := operation.CommitPackage(); err != nil {
		return rollback(fmt.Errorf("unmerge: commit journal: %w", err))
	}
	if cfg.AfterCommit != nil {
		if err := cfg.AfterCommit(); err != nil {
			return &PostCommitError{Err: err}
		}
	}
	// A cleanup failure cannot invalidate an already durable unmerge.
	_ = operation.ReleasePackagePayload()
	return nil
}

type contentsEntry = contents.Entry

func parseContents(text string) ([]contentsEntry, error) { return contents.Parse(text) }

func formatContentsObj(path, md5sum string, mtime int64) string {
	return fmt.Sprintf("obj %s %s %d", path, md5sum, mtime)
}

func formatContentsDir(path string) string {
	return fmt.Sprintf("dir %s", path)
}

func formatContentsSym(path, target string, mtime int64) string {
	return fmt.Sprintf("sym %s -> %s %d", path, target, mtime)
}

// PMS 13.5 permits independent copies. A staged hard link can span
// filesystem boundaries after installation, for example /usr and /var.
func installLinkedFile(link func(string, string) error, first, digest, src, dst string, info os.FileInfo, builder *imagepolicy.Builder) (string, error) {
	err := link(first, dst)
	if err == nil {
		return digest, nil
	}
	if !errors.Is(err, syscall.EXDEV) && !errors.Is(err, syscall.EMLINK) && !errors.Is(err, syscall.EOPNOTSUPP) {
		return "", fmt.Errorf("preserve hardlink %s -> %s: %w", dst, first, err)
	}
	stat, _ := info.Sys().(*syscall.Stat_t)
	return copyFile(src, dst, info.Mode(), info.ModTime(), stat, builder)
}

func copyFile(src, dst string, mode os.FileMode, modTime time.Time, stat *syscall.Stat_t, builder *imagepolicy.Builder) (string, error) {
	in, _, err := openRegular(src)
	if err != nil {
		return "", err
	}
	defer in.Close()

	// The prepared path must still be absent. Never truncate an object
	// that appeared since the journaled removal.
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return "", err
	}
	h := md5.New()
	w := io.MultiWriter(out, h)
	if _, err := io.Copy(w, in); err != nil {
		out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	if stat != nil {
		uid, gid := builder.Ownership(int(stat.Uid), int(stat.Gid))
		if err := os.Chown(dst, uid, gid); err != nil {
			return "", err
		}
	}
	if err := os.Chmod(dst, mode.Perm()|mode&os.ModeSetuid|mode&os.ModeSetgid|mode&os.ModeSticky); err != nil {
		return "", err
	}
	if err := copyXattrs(src, dst, false); err != nil {
		return "", err
	}
	if err := filemeta.SetTimes(dst, modTime, modTime); err != nil {
		return "", err
	}

	md5sum := hex.EncodeToString(h.Sum(nil))
	return md5sum, nil
}

func md5File(path string) (string, error) {
	input, _, err := openRegular(path)
	if err != nil {
		return "", err
	}
	defer input.Close()
	h := md5.New()
	if _, err := io.Copy(h, input); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func isEmptyDir(path string) bool {
	dh, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() {
		if cerr := dh.Close(); cerr != nil { /* Best effort */
		}
	}()
	names, err := dh.Readdirnames(1)
	return err == io.EOF && len(names) == 0
}

func removeEmptyParents(paths []string) error {
	parents := make(map[string]bool)
	for _, p := range paths {
		dir := filepath.Dir(p)
		for dir != "/" && dir != "." {
			parents[dir] = true
			dir = filepath.Dir(dir)
		}
	}

	var ordered []string
	for p := range parents {
		ordered = append(ordered, p)
	}
	sortByDepth(ordered)

	for _, p := range ordered {
		if isEmptyDir(p) {
			if err := os.Remove(p); err != nil {
				if !os.IsNotExist(err) {
					return err
				}
			}
		}
	}
	return nil
}

func sortByDepth(dirs []string) {
	for i := 0; i < len(dirs)-1; i++ {
		for j := i + 1; j < len(dirs); j++ {
			if depth(dirs[i]) < depth(dirs[j]) {
				dirs[i], dirs[j] = dirs[j], dirs[i]
			}
		}
	}
}

func depth(p string) int {
	return strings.Count(filepath.Clean(p), string(os.PathSeparator))
}
