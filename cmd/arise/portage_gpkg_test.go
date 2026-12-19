package main

import (
	"bytes"
	"compress/bzip2"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/rebuild"
)

// Hooks may call has_version or best_version. Handle worker callbacks
// like the real CLI instead of recursively starting the entire test suite.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "__phase-query" {
		os.Exit(runPhaseQuery(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// Optional offline conformance check against real Portage-built archives.
// No package code is sourced by this preflight.
func TestPortageGPKGArchivePreflight(t *testing.T) {
	dir := os.Getenv("ARISE_TEST_PORTAGE_GPKGS")
	if dir == "" {
		t.Skip("set ARISE_TEST_PORTAGE_GPKGS and ARISE_TEST_PORTAGE_KEYRING for real signed archives")
	}
	keyring := os.Getenv("ARISE_TEST_PORTAGE_KEYRING")
	files, err := filepath.Glob(filepath.Join(dir, "*.gpkg.tar"))
	if err != nil || len(files) == 0 || !filepath.IsAbs(keyring) {
		t.Fatal("expected a directory of signed GPKGs and an absolute trusted keyring path")
	}
	var index *binpkg.PackagesIndex
	if path := os.Getenv("ARISE_TEST_PORTAGE_INDEX"); path != "" {
		index, err = binpkg.ReadPackagesIndex(path)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			var planned string
			if index != nil {
				file, planned = acquirePortageFixture(t, index, file, keyring)
			}
			pkg, err := binpkg.ReadGPKGWithPolicy(t.Context(), file, binpkg.SignaturePolicy(true, keyring))
			if err != nil {
				t.Fatal(err)
			}
			info, err := pkg.Info()
			if err != nil {
				t.Fatal(err)
			}
			if info.PhaseEnvABI != "" || binpkg.BinaryLifecycleError(info.DefinedPhases) == nil || len(bytes.TrimSpace(pkg.Metadata["environment.bz2"])) == 0 {
				t.Fatal("expected a Portage package with hooks")
			}
			root := t.TempDir()
			cfg := &rebuild.RebuildConfig{
				RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"),
				WorkDirBase: t.TempDir(), JournalDir: t.TempDir(), PhaseProtocol: true,
				BinaryPackageRequireSignature: true, BinaryPackageTrustedKeyring: keyring,
				BinaryPackagePath: file, BinaryMetadataSHA256: planned,
			}
			if err := rebuild.PreflightBinaryPackageContext(t.Context(), "="+info.CPV(), cfg); err != nil {
				t.Fatal(err)
			}
			// Explicit opt-in for an isolated test system only. Package
			// hooks can call host tools even with a temporary ROOT.
			if os.Getenv("ARISE_TEST_INSTALL_PORTAGE_GPKGS") == "1" {
				checkPortageInstall(t, info, cfg)
			}
		})
	}
}

// Replay the saved binhost response over loopback to exercise the same
// digest, manifest, metadata, and cache publication checks as a live fetch.
func acquirePortageFixture(t *testing.T, index *binpkg.PackagesIndex, file, keyring string) (string, string) {
	t.Helper()
	cache := t.TempDir()
	for _, entry := range index.Packages {
		if filepath.Base(entry["PATH"]) != filepath.Base(file) {
			continue
		}
		info, err := binpkg.PackageInfoFromIndex(entry, cache)
		if err != nil {
			t.Fatal(err)
		}
		host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/"+entry["PATH"] {
				t.Errorf("unexpected request %s", r.URL.Path)
				http.NotFound(w, r)
				return
			}
			http.ServeFile(w, r, file)
		}))
		defer host.Close()
		path, err := binpkg.AcquireIndexedPackage(t.Context(), host.URL, cache, entry, binpkg.SignaturePolicy(true, keyring))
		if err != nil {
			t.Fatal(err)
		}
		// A second acquisition must verify the saved archive without
		// needing the original host to be reachable.
		host.Close()
		reused, err := binpkg.AcquireIndexedPackage(t.Context(), host.URL, cache, entry, binpkg.SignaturePolicy(true, keyring))
		if err != nil || reused != path {
			t.Fatalf("offline cache reuse: %q %v", reused, err)
		}
		return path, info.SelectionSHA256()
	}
	t.Fatalf("no matching index entry for %s", file)
	return "", ""
}

func checkPortageInstall(t *testing.T, info *binpkg.BinPkgInfo, cfg *rebuild.RebuildConfig) {
	t.Helper()
	cfg.ConfigRoot = cfg.RootDir
	cfg.RepoDir = t.TempDir()
	cfg.PhaseLogDir = t.TempDir()
	for _, replace := range []bool{false, true} {
		cfg.AllowLiveReplacement = replace
		var ran, want []string
		cfg.OnPhaseStart = func(name string) { ran = append(ran, name) }
		if err := rebuild.InstallBinaryPackage(t.Context(), "="+info.CPV(), cfg); err != nil {
			t.Fatalf("phases %v: %v", ran, err)
		}
		t.Logf("%s ran %v", info.CPV(), ran)
		for _, phase := range []string{"pretend", "setup", "preinst", "prerm", "postrm", "postinst"} {
			if !replace && (phase == "prerm" || phase == "postrm") {
				continue
			}
			if slices.Contains(strings.Fields(info.DefinedPhases), phase) {
				want = append(want, "pkg_"+phase)
			}
		}
		if !slices.Equal(ran, want) {
			t.Fatalf("expected %v, got %v", want, ran)
		}
	}
	dir := filepath.Join(cfg.VdbDir, info.CPV())
	f, err := os.Open(filepath.Join(dir, "environment.bz2"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	environment, err := io.ReadAll(bzip2.NewReader(f))
	if err != nil || !phaseproto.HasCompleteSavedEnvironment(environment) {
		t.Fatalf("missing installed state: %v", err)
	}
}
