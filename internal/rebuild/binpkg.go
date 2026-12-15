package rebuild

import (
	"bytes"
	"compress/bzip2"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/imagepolicy"
	"github.com/airencracken/arise/internal/llvmtargets"
	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/worklease"
	dsbzip2 "github.com/dsnet/compress/bzip2"
)

const maxBinaryEnvironmentBytes = 64 << 20

func publishBuiltGPKG(ctx context.Context, cfg *RebuildConfig, builder *imagepolicy.Builder, category, pf, image string, metadata map[string]string, environment []byte) (string, error) {
	if cfg.PackageDir == "" {
		return "", fmt.Errorf("rebuild: PKGDIR is required when building a binary package")
	}
	lock, err := lockPackageIndex(cfg.PackageDir)
	if err != nil {
		return "", err
	}
	defer unlockPackageIndex(lock)
	indexPath := filepath.Join(cfg.PackageDir, "Packages")
	index, err := readOrCreatePackageIndex(indexPath)
	if err != nil {
		return "", err
	}
	cpv := category + "/" + pf
	buildID := nextBuildID(index, cpv)
	parsed, err := atom.Parse(cpv)
	if err != nil || parsed.Version == nil {
		return "", fmt.Errorf("rebuild: invalid package identity %s", cpv)
	}
	// An interrupted publication can leave an archive ahead of the index.
	// Reserve a fresh name and never replace an unindexed build.
	var destination, buildIDText string
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if buildID == 0 {
			return "", fmt.Errorf("rebuild: exhausted build IDs for %s", cpv)
		}
		buildIDText = strconv.FormatUint(buildID, 10)
		destination = filepath.Join(cfg.PackageDir, category, parsed.Package, pf+"-"+buildIDText+".gpkg.tar")
		if _, err := os.Lstat(destination); os.IsNotExist(err) {
			break
		} else if err != nil {
			return "", err
		}
		buildID++
	}
	metadata = cloneMetadata(metadata)
	metadata["BUILD_ID"] = buildIDText
	encoded := make(map[string][]byte, len(metadata)+1)
	for name, value := range metadata {
		encoded[name] = []byte(strings.TrimSuffix(value, "\n") + "\n")
	}
	if len(environment) != 0 {
		var compressed bytes.Buffer
		writer, err := dsbzip2.NewWriter(&compressed, nil)
		if err != nil {
			return "", fmt.Errorf("rebuild: create binary environment compressor: %w", err)
		}
		if _, err := writer.Write(environment); err != nil {
			_ = writer.Close()
			return "", fmt.Errorf("rebuild: compress binary environment: %w", err)
		}
		if err := writer.Close(); err != nil {
			return "", fmt.Errorf("rebuild: finish binary environment: %w", err)
		}
		encoded["environment.bz2"] = compressed.Bytes()
	}

	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return "", fmt.Errorf("rebuild: create binary package directory: %w", err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(destination), "."+filepath.Base(destination)+".part-*")
	if err != nil {
		return "", fmt.Errorf("rebuild: create binary package temporary file: %w", err)
	}
	temporaryPath := temporary.Name()
	if err := temporary.Close(); err != nil {
		_ = os.Remove(temporaryPath)
		return "", err
	}
	_ = os.Remove(temporaryPath)
	defer os.Remove(temporaryPath)
	if err := binpkg.CreateGPKG(ctx, binpkg.GPKGCreateRequest{
		Path: temporaryPath, Basename: pf, ImageRoot: image,
		Builder: builder, OnNotice: cfg.fireNotice,
		Metadata: encoded, ModTime: time.Unix(0, 0).UTC(),
	}); err != nil {
		return "", fmt.Errorf("rebuild: create GPKG: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.Link(temporaryPath, destination); err != nil {
		return "", fmt.Errorf("rebuild: publish GPKG: %w", err)
	}
	if err := os.Remove(temporaryPath); err != nil {
		return "", err
	}
	directory, err := os.Open(filepath.Dir(destination))
	if err != nil {
		return "", fmt.Errorf("rebuild: open binary package directory: %w", err)
	}
	syncErr := directory.Sync()
	closeErr := directory.Close()
	if syncErr != nil {
		return "", fmt.Errorf("rebuild: sync binary package directory: %w", syncErr)
	}
	if closeErr != nil {
		return "", fmt.Errorf("rebuild: close binary package directory: %w", closeErr)
	}
	info, err := binpkg.ReadInfo(destination)
	if err != nil {
		return "", fmt.Errorf("rebuild: inspect published GPKG: %w", err)
	}
	entry, err := binpkg.NewPackageIndexEntry(destination, cfg.PackageDir, info, encoded)
	if err != nil {
		return "", fmt.Errorf("rebuild: index published GPKG: %w", err)
	}
	index.Packages = append(index.Packages, entry)
	if err := binpkg.WritePackagesIndexContext(ctx, indexPath, index, time.Now().UTC()); err != nil {
		return "", fmt.Errorf("rebuild: publish Packages index: %w", err)
	}
	return destination, nil
}

func lockPackageIndex(packageDir string) (*os.File, error) {
	if err := os.MkdirAll(packageDir, 0o755); err != nil {
		return nil, fmt.Errorf("rebuild: create PKGDIR: %w", err)
	}
	lock, err := os.OpenFile(filepath.Join(packageDir, ".arise-packages.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("rebuild: open Packages lock: %w", err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("rebuild: lock Packages index: %w", err)
	}
	return lock, nil
}

func unlockPackageIndex(lock *os.File) {
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	_ = lock.Close()
}

func readOrCreatePackageIndex(path string) (*binpkg.PackagesIndex, error) {
	index, err := binpkg.ReadPackagesIndex(path)
	if err == nil {
		return index, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return &binpkg.PackagesIndex{Header: map[string]string{"VERSION": "0"}}, nil
	}
	return nil, fmt.Errorf("rebuild: read Packages index: %w", err)
}

func nextBuildID(index *binpkg.PackagesIndex, cpv string) uint64 {
	var maximum uint64
	for _, entry := range index.Packages {
		if entry["CPV"] != cpv {
			continue
		}
		if value, err := strconv.ParseUint(entry["BUILD_ID"], 10, 64); err == nil && value > maximum {
			maximum = value
		}
	}
	return maximum + 1
}

func cloneMetadata(source map[string]string) map[string]string {
	result := make(map[string]string, len(source)+1)
	for key, value := range source {
		result[key] = value
	}
	return result
}

func InstallBinaryPackage(ctx context.Context, atomStr string, cfg *RebuildConfig) (returnErr error) {
	if cfg == nil || cfg.BinaryPackagePath == "" {
		return fmt.Errorf("rebuild: binary package path is required")
	}
	root, err := filepath.Abs(cfg.RootDir)
	if err != nil {
		return err
	}
	if filepath.Clean(root) == string(filepath.Separator) && !cfg.AllowLiveRoot {
		return fmt.Errorf("rebuild: refusing live ROOT binary merge without authorization")
	}
	requested, err := atom.Parse(atomStr)
	if err != nil || requested.Version == nil {
		return fmt.Errorf("rebuild: binary merge requires an exact atom")
	}
	info, err := binpkg.ReadInfo(cfg.BinaryPackagePath)
	if err != nil {
		return fmt.Errorf("rebuild: inspect binary package: %w", err)
	}
	if info.Category != requested.Category || info.Package != requested.Package ||
		info.Version != requested.Version.Raw {
		return fmt.Errorf("rebuild: binary package identity %s does not match %s", info.CPV(), atomStr)
	}
	if err := checkPlannedBinary(info, cfg); err != nil {
		return err
	}
	gpkgPolicy := binpkg.SignaturePolicy(cfg.BinaryPackageRequireSignature, cfg.BinaryPackageTrustedKeyring)
	metadataBytes, metadata, environment, hasHooks, err := checkedBinaryMetadata(ctx, info, cfg)
	if err != nil {
		return err
	}
	if err := ensureWorkDirectory(cfg.WorkDirBase); err != nil {
		return err
	}
	image, err := os.MkdirTemp(cfg.WorkDirBase, "binary-"+requested.Package+"-*")
	if err != nil {
		return fmt.Errorf("rebuild: create binary image: %w", err)
	}
	imageLease, err := worklease.Track(image)
	if err != nil {
		os.RemoveAll(image)
		return fmt.Errorf("track scratch directory: %w", err)
	}
	defer imageLease.Close()
	defer os.RemoveAll(image)
	cfg.fireStage("extract")
	if binpkg.IsGPKG(cfg.BinaryPackagePath) {
		err = binpkg.ExtractMatchingGPKG(ctx, cfg.BinaryPackagePath, image, gpkgPolicy, metadataBytes)
	} else {
		err = binpkg.ExtractWithGPKGPolicy(ctx, cfg.BinaryPackagePath, image, gpkgPolicy)
	}
	if err != nil {
		return fmt.Errorf("rebuild: extract binary package: %w", err)
	}
	if err := llvmtargets.ValidateImage(image, info.Category, info.Package, metadata); err != nil {
		return err
	}
	if cfg.CommitLock != nil {
		cfg.CommitLock.Lock()
		defer cfg.CommitLock.Unlock()
	}
	if cfg.BeginMutation != nil {
		release, beginErr := cfg.BeginMutation(ctx)
		if beginErr != nil {
			return fmt.Errorf("rebuild: enter binary mutation boundary: %w", beginErr)
		}
		if release == nil {
			return fmt.Errorf("rebuild: binary mutation boundary returned a nil release function")
		}
		defer func() {
			if releaseErr := release(); releaseErr != nil {
				if returnErr != nil {
					returnErr = fmt.Errorf("%v; rebuild: leave binary mutation boundary: %w", returnErr, releaseErr)
				} else {
					returnErr = fmt.Errorf("rebuild: leave binary mutation boundary: %w", releaseErr)
				}
			}
		}()
	}
	cfg.fireStage("merge")
	mergeCfg := merge.MergeConfig{
		OnNotice: cfg.fireNotice,
		RootDir:  cfg.RootDir, VdbDir: cfg.VdbDir,
		Category: info.Category, Package: info.Package, Version: info.Version,
		JournalDir: cfg.JournalDir, AllowLiveRoot: cfg.AllowLiveRoot,
		AllowLiveReplacement: cfg.AllowLiveReplacement,
		VDBLockHeld:          cfg.VDBLockHeld, VDBMetadata: metadata, Environment: environment,
		OnStage: cfg.fireStage, OnProgress: cfg.fireProgress,
	}
	cfg.applyMergePolicy(&mergeCfg)
	if cfg.AllowLiveUpgrade || cfg.AllowLiveReplacement {
		mergeCfg.ReplacedVDBPath, err = findInstalledReplacement(cfg.VdbDir, info.Category, info.Package,
			info.Version, metadata["SLOT"], cfg.AllowLiveReplacement)
		if err != nil {
			return fmt.Errorf("rebuild: select installed binary replacement: %w", err)
		}
		if err := binaryInstalledLifecycleError(mergeCfg.ReplacedVDBPath); err != nil {
			return err
		}
	}
	if hasHooks {
		hooks, err := prepareBinaryHooks(ctx, cfg, info, image, metadataBytes, &mergeCfg)
		if err != nil {
			return err
		}
		defer func() { returnErr = errors.Join(returnErr, hooks.Close()) }()
		if err := llvmtargets.ValidateImage(image, info.Category, info.Package, metadata); err != nil {
			return err
		}
	}
	mergeErr := merge.Merge(ctx, image, mergeCfg)
	committed := mergeErr == nil
	if !committed {
		var postCommit *merge.PostCommitError
		committed = errors.As(mergeErr, &postCommit)
	}
	if committed && cfg.OnTransactionCommit != nil {
		if callbackErr := cfg.OnTransactionCommit(mergeErr); callbackErr != nil {
			return &merge.PostCommitError{Err: fmt.Errorf("record committed binary transaction: %w", callbackErr)}
		}
	}
	return mergeErr
}

func checkBinaryPrefix(prefix, target string) error {
	if (prefix != "" && prefix != "/") || (target != "" && target != "/") {
		return fmt.Errorf("rebuild: binary installation with EPREFIX is not supported (package %q, target %q)", prefix, target)
	}
	return nil
}

func checkPlannedBinary(info *binpkg.BinPkgInfo, cfg *RebuildConfig) error {
	if err := checkBinaryPrefix(info.EPrefix, cfg.EPrefix); err != nil {
		return err
	}
	if cfg.BinaryMetadataSHA256 != "" && cfg.BinaryMetadataSHA256 != info.SelectionSHA256() {
		return fmt.Errorf("rebuild: binary metadata changed after planning %s, review a fresh plan", info.CPV())
	}
	if err := info.CheckLifecycle(cfg.BinaryPackageRequireSignature && cfg.BinaryPackageTrustedKeyring != ""); err != nil {
		return err
	}
	return checkBinarySelection(info, cfg.SelectedSlot)
}

func checkBinarySelection(info *binpkg.BinPkgInfo, slot string) error {
	if err := binpkg.BinaryExecutionABIError(info.PhaseEnvABI); err != nil {
		return err
	}
	if slot != "" {
		selectedSlot := info.Slot + "/" + info.EffectiveSubslot()
		if selectedSlot != slot && info.Slot != slot {
			return fmt.Errorf("rebuild: binary package slot %s does not match selected slot %s", selectedSlot, slot)
		}
	}
	return nil
}

func PreflightBinaryPackage(atomStr string, cfg *RebuildConfig) error {
	if cfg == nil || cfg.BinaryPackagePath == "" || !filepath.IsAbs(cfg.BinaryPackagePath) {
		return fmt.Errorf("rebuild: preflight binary package path must be absolute")
	}
	for label, path := range map[string]string{
		"ROOT": cfg.RootDir, "VDB": cfg.VdbDir, "work": cfg.WorkDirBase, "journal": cfg.JournalDir,
	} {
		if path == "" || !filepath.IsAbs(path) {
			return fmt.Errorf("rebuild: preflight %s path must be absolute", label)
		}
	}
	requested, err := atom.Parse(atomStr)
	if err != nil || requested.Version == nil {
		return fmt.Errorf("rebuild: preflight binary requires an exact atom")
	}
	info, err := binpkg.ReadInfoWithPolicy(context.Background(), cfg.BinaryPackagePath, binpkg.SignaturePolicy(cfg.BinaryPackageRequireSignature, cfg.BinaryPackageTrustedKeyring))
	if err != nil {
		return err
	}
	if info.CPV() != requested.Category+"/"+requested.Package+"-"+requested.Version.Raw {
		return fmt.Errorf("rebuild: preflight binary identity mismatch")
	}
	if err := checkPlannedBinary(info, cfg); err != nil {
		return err
	}
	if binpkg.BinaryLifecycleError(info.DefinedPhases) != nil {
		if _, _, _, _, err := checkedBinaryMetadata(context.Background(), info, cfg); err != nil {
			return err
		}
	}
	if cfg.AllowLiveUpgrade || cfg.AllowLiveReplacement {
		previous, err := findInstalledReplacement(cfg.VdbDir, info.Category, info.Package, info.Version, info.Slot, cfg.AllowLiveReplacement)
		if err != nil {
			return err
		}
		if err := binaryInstalledLifecycleError(previous); err != nil {
			return err
		}
	}
	return ensureWorkDirectory(cfg.WorkDirBase)
}

func binaryEnvironmentLifecycleError(environment []byte) error {
	functions, err := lifecycleFunctionsFromReader(bytes.NewReader(environment))
	if err != nil {
		return fmt.Errorf("rebuild: inspect binary lifecycle: %w", err)
	}
	phases := make([]string, 0, len(functions))
	for phase := range functions {
		phases = append(phases, phase)
	}
	sort.Strings(phases)
	for _, phase := range phases {
		if err := binpkg.BinaryLifecycleError(phase); err != nil {
			return err
		}
	}
	return nil
}

func binaryInstalledLifecycleError(path string) error {
	phases, err := os.ReadFile(filepath.Join(path, "DEFINED_PHASES"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := binpkg.BinaryLifecycleError(string(phases)); err != nil {
		return err
	}
	file, err := os.Open(filepath.Join(path, "environment.bz2"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	environment, err := io.ReadAll(io.LimitReader(bzip2.NewReader(file), maxBinaryEnvironmentBytes+1))
	if err != nil {
		return fmt.Errorf("rebuild: inspect installed binary replacement environment: %w", err)
	}
	if len(environment) > maxBinaryEnvironmentBytes {
		return fmt.Errorf("rebuild: installed binary replacement environment exceeds limits")
	}
	return binaryEnvironmentLifecycleError(environment)
}

func checkedBinaryMetadata(ctx context.Context, info *binpkg.BinPkgInfo, cfg *RebuildConfig) (metadataBytes map[string][]byte, metadata map[string]string, environment []byte, hasHooks bool, resultErr error) {
	gpkgPolicy := binpkg.SignaturePolicy(cfg.BinaryPackageRequireSignature, cfg.BinaryPackageTrustedKeyring)
	var err error
	if binpkg.IsGPKG(cfg.BinaryPackagePath) {
		pkg, policyErr := binpkg.ReadGPKGWithPolicy(ctx, cfg.BinaryPackagePath, gpkgPolicy)
		if policyErr != nil {
			return nil, nil, nil, false, fmt.Errorf("rebuild: verify binary package: %w", policyErr)
		}
		verified, err := pkg.Info()
		if err != nil || verified.SelectionSHA256() != info.SelectionSHA256() || verified.PhaseEnvABI != info.PhaseEnvABI || verified.BuildID != info.BuildID {
			return nil, nil, nil, false, fmt.Errorf("rebuild: GPKG selection changed before installation")
		}
		metadataBytes = pkg.Metadata
	} else {
		metadataBytes, err = binpkg.ReadMetadata(ctx, cfg.BinaryPackagePath)
	}
	if err != nil {
		return nil, nil, nil, false, fmt.Errorf("rebuild: read binary package metadata: %w", err)
	}
	metadata = make(map[string]string)

	for name, value := range metadataBytes {
		switch name {
		case "CONTENTS", ".environment":
			continue
		case "environment.bz2":
			reader := bzip2.NewReader(bytes.NewReader(value))
			environment, err = io.ReadAll(io.LimitReader(reader, maxBinaryEnvironmentBytes+1))
			if err != nil {
				return nil, nil, nil, false, fmt.Errorf("rebuild: decompress binary environment: %w", err)
			}
			if len(environment) > maxBinaryEnvironmentBytes {
				return nil, nil, nil, false, fmt.Errorf("rebuild: binary environment exceeds limits")
			}
			continue
		}
		if filepath.Base(name) != name || strings.ContainsAny(name, `/\`+"\x00") {
			return nil, nil, nil, false, fmt.Errorf("rebuild: unsafe binary metadata name %q", name)
		}
		metadata[name] = strings.TrimSuffix(string(value), "\n")
	}
	for _, required := range []string{"CATEGORY", "PF", "SLOT", "EAPI"} {
		if metadata[required] == "" {
			return nil, nil, nil, false, fmt.Errorf("rebuild: binary package metadata omits %s", required)
		}
	}
	if err := checkBinaryPrefix(metadata["EPREFIX"], cfg.EPrefix); err != nil {
		return nil, nil, nil, false, err
	}
	hasHooks = binpkg.BinaryLifecycleError(info.DefinedPhases) != nil
	if hasHooks {
		if err := verifyBinaryHooks(info, metadata, environment, cfg); err != nil {
			return nil, nil, nil, false, err
		}
	} else if err := binaryEnvironmentLifecycleError(environment); err != nil {
		return nil, nil, nil, false, err
	}

	return metadataBytes, metadata, environment, hasHooks, nil
}
