package binpkg

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	eapis "github.com/airencracken/arise/internal/eapi"
)

// FetchBinhostIndex reads remote planning metadata without downloading package
// payloads or writing the local package cache.
func FetchBinhostIndex(ctx context.Context, host string) (*PackagesIndex, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(host, "/")+"/Packages", nil)
	if err != nil {
		return nil, err
	}
	response, err := (&http.Client{Timeout: 120 * time.Second}).Do(request)
	if err != nil {
		return nil, fmt.Errorf("binpkg: download Packages index: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("binpkg: Packages index returned HTTP %d", response.StatusCode)
	}
	return ParsePackagesIndex(response.Body)
}

// PackageInfoFromIndex accepts an entry from ParsePackagesIndex. Paths identify
// the future local archive; payload verification remains an acquisition step.
func PackageInfoFromIndex(entry PackageIndexEntry, destination string) (*BinPkgInfo, error) {
	parsed, err := atom.Parse(entry["CPV"])
	if err != nil || parsed.Version == nil {
		return nil, fmt.Errorf("binpkg: invalid advertised CPV %q", entry["CPV"])
	}
	path := entry["PATH"]
	if path == "" || path == "." || filepath.IsAbs(path) || filepath.ToSlash(filepath.Clean(path)) != path || path == ".." || strings.HasPrefix(path, "../") {
		return nil, fmt.Errorf("binpkg: unsafe advertised PATH %q", path)
	}
	size, err := strconv.ParseInt(entry["SIZE"], 10, 64)
	if err != nil || size <= 0 || (entry["SHA512"] == "" && entry["BLAKE2B"] == "") {
		return nil, fmt.Errorf("binpkg: advertised %s lacks usable size or digest", entry["CPV"])
	}
	if entry["SLOT"] == "" || entry["EAPI"] == "" {
		return nil, fmt.Errorf("binpkg: advertised %s lacks SLOT or EAPI", entry["CPV"])
	}
	if !eapis.Lookup(entry["EAPI"]).Executable {
		return nil, fmt.Errorf("binpkg: advertised %s has unsupported EAPI %q", entry["CPV"], entry["EAPI"])
	}
	slot, subslot := parseSlot(entry["SLOT"])
	if subslot == "" {
		subslot = slot
	}
	buildTime, _ := strconv.ParseInt(entry["BUILD_TIME"], 10, 64)
	return &BinPkgInfo{
		Category: parsed.Category, Package: parsed.Package, Version: parsed.Version.Raw,
		Slot: slot, Subslot: subslot, EAPI: entry["EAPI"], Use: entry["USE"], IUse: entry["IUSE"],
		Repository: entry["repository"], CHOST: entry["CHOST"], ABI: entry["ABI"],
		CFLAGS: entry["CFLAGS"], CXXFLAGS: entry["CXXFLAGS"], LDFLAGS: entry["LDFLAGS"], RUSTFLAGS: entry["RUSTFLAGS"],
		PhaseEnvABI: entry["ARISE_PHASE_ENV_ABI"], EPrefix: entry["EPREFIX"],
		BuildID: entry["BUILD_ID"], BuildTime: buildTime, Size: size,
		DefinedPhases: entry["DEFINED_PHASES"], RuntimeDeps: runtimeDependencies(entry),
		Path: filepath.Join(destination, filepath.FromSlash(path)),
	}, nil
}

// BinaryLifecycleError names required hooks the binary executor cannot run.
func BinaryLifecycleError(phases string) error {
	for _, phase := range strings.Fields(phases) {
		switch strings.TrimPrefix(phase, "pkg_") {
		case "pretend", "setup", "preinst", "postinst", "prerm", "postrm":
			return fmt.Errorf("binary package requires unsupported lifecycle phase %s; rebuild from source", phase)
		}
	}
	return nil
}

// AcquireIndexedPackage downloads the exact instance selected during planning.
// It preserves size, digest, container and atomic publication checks.
func AcquireIndexedPackage(ctx context.Context, host, destination string, entry PackageIndexEntry, policy GPKGPolicy) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if _, err := PackageInfoFromIndex(entry, destination); err != nil {
		return "", err
	}
	return downloadIndexedPackage(ctx, &http.Client{Timeout: 120 * time.Second}, host, destination, entry, policy)
}

// A digest authenticates bytes against an index entry, but the entry can
// describe a different build. Check the staged bytes before any cache rename.
func validateIndexedArchive(info *BinPkgInfo, entry PackageIndexEntry) error {
	if !eapis.Lookup(entry["EAPI"]).Executable {
		return fmt.Errorf("binpkg: advertised %s has unsupported EAPI %q", entry["CPV"], entry["EAPI"])
	}
	slot, subslot := parseSlot(entry["SLOT"])
	if subslot == "" {
		subslot = slot
	}
	if info.Subslot == "" {
		info.Subslot = info.Slot
	}
	if info.CPV() != entry["CPV"] || info.Slot != slot || info.Subslot != subslot || info.EAPI != entry["EAPI"] ||
		info.CHOST != entry["CHOST"] || info.ABI != entry["ABI"] || info.Repository != entry["repository"] ||
		(entry["BUILD_ID"] != "" && info.BuildID != entry["BUILD_ID"]) ||
		info.EPrefix != entry["EPREFIX"] ||
		(entry["ARISE_PHASE_ENV_ABI"] != "" && info.PhaseEnvABI != entry["ARISE_PHASE_ENV_ABI"]) ||
		!sameFields(info.DefinedPhases, entry["DEFINED_PHASES"]) || !sameFields(info.IUse, entry["IUSE"]) || !sameFields(info.Use, entry["USE"]) {
		return fmt.Errorf("binpkg: archive metadata mismatch for advertised %s", entry["CPV"])
	}
	return info.RuntimeDeps.check(runtimeDependencies(entry))
}

func sameFields(left, right string) bool {
	a, b := strings.Fields(left), strings.Fields(right)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// SelectionSHA256 binds the resolver's dependency and compatibility inputs to
// the approved plan. Archive integrity and provenance are checked separately.
func (info *BinPkgInfo) SelectionSHA256() string {
	ordered := func(value string) []string {
		fields := strings.Fields(value)
		slices.Sort(fields)
		return fields
	}
	identity := []string{info.CPV(), info.Slot, info.EffectiveSubslot(), info.Repository, info.EAPI, info.CHOST, info.ABI}
	// Keep approved native rescue plans stable. Only offset installations
	// add a field to the existing identity.
	if info.EPrefix != "" && info.EPrefix != "/" {
		identity = append(identity, info.EPrefix)
	}
	data, _ := json.Marshal([][]string{
		identity,
		ordered(info.IUse), ordered(info.Use), ordered(info.DefinedPhases),
		strings.Fields(info.RuntimeDeps.RDepend), strings.Fields(info.RuntimeDeps.PDepend), strings.Fields(info.RuntimeDeps.IDepend),
	})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// RuntimeDependencies holds the requirements relevant to binary installation.
// Do not sort tokens inside a dependency expression: grouping and USE guards
// determine which providers are needed.
type RuntimeDependencies struct{ RDepend, PDepend, IDepend string }

func runtimeDependencies(meta map[string]string) RuntimeDependencies {
	return RuntimeDependencies{meta["RDEPEND"], meta["PDEPEND"], meta["IDEPEND"]}
}

func (deps RuntimeDependencies) conditional() bool {
	return strings.Contains(deps.RDepend, "?") || strings.Contains(deps.PDepend, "?") || strings.Contains(deps.IDepend, "?")
}

func (deps RuntimeDependencies) check(expected RuntimeDependencies) error {
	for _, field := range []struct{ name, actual, want string }{
		{"RDEPEND", deps.RDepend, expected.RDepend}, {"PDEPEND", deps.PDepend, expected.PDepend}, {"IDEPEND", deps.IDepend, expected.IDepend},
	} {
		if field.actual != field.want && !slices.Equal(strings.Fields(field.actual), strings.Fields(field.want)) {
			return fmt.Errorf("binpkg: %s differs from planned dependencies", field.name)
		}
	}
	return nil
}
