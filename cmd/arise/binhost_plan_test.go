package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/transactionlog"
)

func TestRemoteBinaryPlanningProcess(t *testing.T) {
	root := os.Getenv("ARISE_REMOTE_BINARY_TEST_ROOT")
	if root == "" {
		return
	}
	*vdbDir, *worldFile = filepath.Join(root, "var/db/pkg"), filepath.Join(root, "world")
	*portageConfigRoot, *resumeFile = filepath.Join(root, "config"), filepath.Join(root, "resume")
	*binpkgDir, *workDir, *journalDir = filepath.Join(root, "packages"), filepath.Join(root, "work"), filepath.Join(root, "journal")
	isolateInstallRoots(t, root)
	*emergeLog = filepath.Join(root, "merge.log")
	if os.Getenv("ARISE_REMOTE_BINARY_TEST_MODE") == "remove" {
		runUninstall([]string{"app-misc/demo"}, filepath.Join(root, "repo"))
		os.Exit(0)
	}
	if os.Getenv("ARISE_REMOTE_BINARY_TEST_MODE") == "source" {
		runInstall([]string{"app-misc/dependency"}, filepath.Join(root, "db"), filepath.Join(root, "repo"))
		os.Exit(0)
	}
	*getbinpkgOnly = true
	*pretend = os.Getenv("ARISE_REMOTE_BINARY_TEST_MODE") == "pretend"
	*ask = !*pretend
	runInstall([]string{"app-misc/demo"}, filepath.Join(root, "db"), filepath.Join(root, "repo"))
	os.Exit(0)
}

func TestRemoteBinaryPlanningAcquiresOnlyAfterConfirmation(t *testing.T) {
	for _, mode := range []string{"pretend", "decline", "execute", "collision", "cached", "stale"} {
		t.Run(mode, func(t *testing.T) {
			root, hostRoot := t.TempDir(), t.TempDir()
			for _, dir := range []string{"config", "repo", "var/db/pkg"} {
				if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
					t.Fatal(err)
				}
			}
			index := &binpkg.PackagesIndex{Header: map[string]string{"VERSION": "0"}}
			entries := make(chan *metadata.PackageMetadata, 2)
			for _, name := range []string{"demo", "dependency"} {
				image := filepath.Join(hostRoot, "image-"+name)
				if err := os.MkdirAll(filepath.Join(image, "usr/share/audit"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(image, "usr/share/audit", name), []byte(name), 0644); err != nil {
					t.Fatal(err)
				}
				archive := filepath.Join(hostRoot, name+"-1.gpkg.tar")
				meta := map[string][]byte{"CATEGORY": []byte("app-misc"), "PF": []byte(name + "-1"), "SLOT": []byte("0"), "EAPI": []byte("8"), "repository": []byte("test")}
				record := &metadata.PackageMetadata{Category: "app-misc", Package: name, Version: "1", SLOT: "0", EAPI: "8", KEYWORDS: "amd64", Repository: "test", RepositoryPath: filepath.Join(root, "repo")}
				if name == "demo" {
					record.RDEPEND, record.BDEPEND = "app-misc/dependency", "dev-build/unavailable-source-tool"
					meta["RDEPEND"] = []byte(record.RDEPEND)
				} else {
					// Match the implicit ARCH flag of the source reinstall.
					meta["USE"] = []byte("amd64")
				}
				entries <- record
				if err := binpkg.CreateGPKG(context.Background(), binpkg.GPKGCreateRequest{Path: archive, Basename: name + "-1", ImageRoot: image, Metadata: meta}); err != nil {
					t.Fatal(err)
				}
				info, err := binpkg.ReadInfo(archive)
				if err != nil {
					t.Fatal(err)
				}
				entry, err := binpkg.NewPackageIndexEntry(archive, hostRoot, info, meta)
				if err != nil {
					t.Fatal(err)
				}
				index.Packages = append(index.Packages, entry)
				if mode == "cached" || mode == "stale" {
					old := filepath.Join(root, "packages", filepath.Base(archive))
					if err := os.MkdirAll(filepath.Dir(old), 0755); err != nil {
						t.Fatal(err)
					}
					if mode == "stale" && name == "demo" {
						// Same package and metadata, different image.
						if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: old, Basename: name + "-1", ImageRoot: t.TempDir(), Metadata: meta}); err != nil {
							t.Fatal(err)
						}
					} else if err := os.Link(archive, old); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "collision" && name == "demo" {
					meta["PF"] = []byte("other-1")
					old := filepath.Join(root, "packages", filepath.Base(archive))
					if err := os.MkdirAll(filepath.Dir(old), 0755); err != nil {
						t.Fatal(err)
					}
					if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: old, Basename: "other-1", ImageRoot: t.TempDir(), Metadata: meta}); err != nil {
						t.Fatal(err)
					}
				}
			}
			close(entries)
			if err := binpkg.WritePackagesIndex(filepath.Join(hostRoot, "Packages"), index, time.Unix(1, 0)); err != nil {
				t.Fatal(err)
			}
			db, err := ingest.OpenDB(filepath.Join(root, "db"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ingest.Ingest(db, entries); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			var indexRequests, archiveRequests atomic.Int32
			files := http.FileServer(http.Dir(hostRoot))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/Packages" {
					indexRequests.Add(1)
				} else {
					archiveRequests.Add(1)
				}
				files.ServeHTTP(w, r)
			}))
			defer server.Close()
			if err := os.WriteFile(filepath.Join(root, "config/make.conf"), []byte("ARCH=amd64\nACCEPT_KEYWORDS=amd64\nPORTAGE_BINHOST=\""+server.URL+"\"\n"), 0644); err != nil {
				t.Fatal(err)
			}
			command := exec.Command(os.Args[0], "-test.run=^TestRemoteBinaryPlanningProcess$")
			command.Env = append(os.Environ(), "ARISE_REMOTE_BINARY_TEST_ROOT="+root, "ARISE_REMOTE_BINARY_TEST_MODE="+mode, "ROOT="+root)
			answer := "no\n"
			execute := mode != "pretend" && mode != "decline"
			if execute {
				answer = "yes\n"
			}
			command.Stdin = strings.NewReader(answer)
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("remote binary %s: %v\n%s", mode, err, output)
			}
			if indexRequests.Load() != 1 {
				t.Errorf("Packages fetched %d times, want once", indexRequests.Load())
			}
			if execute {
				hits := map[string]int32{"cached": 2, "stale": 1}[mode]
				if archiveRequests.Load() != 2-hits || strings.Count(string(output), "(verified cache)") != int(hits) ||
					strings.Contains(string(output), "Size of downloads: 0 KiB") != (hits == 2) {
					t.Fatalf("acquired %d archives, expected %d cache hits\n%s", archiveRequests.Load(), hits, output)
				}
				for _, name := range []string{"demo", "dependency"} {
					if data, err := os.ReadFile(filepath.Join(root, "usr/share/audit", name)); err != nil || string(data) != name {
						t.Fatalf("binary %s payload = %q, %v", name, data, err)
					}
				}
				checkBinaryTimings(t, root)
				if mode == "execute" {
					t.Run("compare source reinstall", func(t *testing.T) { checkSourceReinstall(t, root) })
					t.Run("remove minimal binary", func(t *testing.T) {
						cmd := exec.Command(os.Args[0], "-test.run=^TestRemoteBinaryPlanningProcess$")
						cmd.Env = append(os.Environ(), "ARISE_REMOTE_BINARY_TEST_ROOT="+root, "ARISE_REMOTE_BINARY_TEST_MODE=remove", "ROOT="+root)
						if result, err := cmd.CombinedOutput(); err != nil {
							t.Fatalf("remove: %v\n%s", err, result)
						}
						for _, path := range []string{"usr/share/audit/demo", "var/db/pkg/app-misc/demo-1"} {
							if _, err := os.Lstat(filepath.Join(root, path)); !os.IsNotExist(err) {
								t.Fatalf("expected removal of %s: %v", path, err)
							}
						}
					})
				}
			} else {
				if archiveRequests.Load() != 0 {
					t.Errorf("planning acquired %d archives", archiveRequests.Load())
				}
				for _, path := range []string{"packages", "world", "resume", "usr", transactionlog.Path} {
					if _, err := os.Lstat(filepath.Join(root, path)); !os.IsNotExist(err) {
						t.Errorf("planning created %s: %v", path, err)
					}
				}
			}
		})
	}
}

func checkBinaryTimings(t *testing.T, root string) {
	t.Helper()
	report, err := transactionlog.Read(t.Context(), root, "", nil)
	if err != nil || report.Malformed != 0 || report.Matched != 1 || report.Transactions[0].Completed != 2 {
		t.Fatalf("missing binary transaction: %+v %v", report, err)
	}
	for _, p := range report.Transactions[0].Packages {
		if p.MergeType != "binary" || p.Repository != "test" || p.CompileMillis != nil || p.Completed == nil || !p.Completed.After(p.Started) {
			t.Fatalf("unexpected binary measurement %+v", p)
		}
	}
}

// Use the same installation, cache and logs for both paths. No synthetic
// time values or speed assumptions, even for the tiny test ebuild.
func checkSourceReinstall(t *testing.T, root string) {
	t.Helper()
	dir := filepath.Join(root, "var/db/pkg/app-misc/dependency-1")
	if err := validateUninstallVDB(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("sandbox"); err != nil {
		t.Skip("Portage sandbox is unavailable")
	}
	const ebuild = `EAPI=8
SLOT=0
KEYWORDS=amd64
src_unpack() { mkdir -p "$S"; }
src_compile() { echo source > "$T/dependency"; }
src_install() { insinto /usr/share/audit; doins "$T/dependency"; }
pkg_preinst() { [[ $REPLACING_VERSIONS == 1 ]] || die "lost old version"; }
`
	for _, name := range []string{"repo/profiles", "repo/eclass", "repo/app-misc/dependency", "config/repos.conf"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{
		"repo/profiles/repo_name":                      "test\n",
		"repo/app-misc/dependency/dependency-1.ebuild": ebuild,
		"config/repos.conf/test.conf":                  "[test]\nlocation = " + filepath.Join(root, "repo") + "\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRemoteBinaryPlanningProcess$")
	cmd.Env = append(os.Environ(), "ARISE_REMOTE_BINARY_TEST_ROOT="+root, "ARISE_REMOTE_BINARY_TEST_MODE=source", "ROOT="+root)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("source reinstall: %v\n%s", err, output)
	}
	if data, err := os.ReadFile(filepath.Join(root, "usr/share/audit/dependency")); err != nil || string(data) != "source\n" {
		t.Fatalf("source reinstall payload %q: %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "ARISE_BINARY_NO_HOOKS")); !os.IsNotExist(err) {
		t.Fatalf("source reinstall retained the binary marker: %v", err)
	}
	t.Setenv("ROOT", root)
	t.Setenv("EPREFIX", "")
	db, cache, conf, log := *vdbDir, *binpkgDir, *portageConfigRoot, *emergeLog
	defer func() { *vdbDir, *binpkgDir, *portageConfigRoot, *emergeLog = db, cache, conf, log }()
	*vdbDir, *binpkgDir = filepath.Join(root, "var/db/pkg"), filepath.Join(root, "packages")
	*portageConfigRoot, *emergeLog = filepath.Join(root, "config"), filepath.Join(root, "merge.log")
	var out, stderr bytes.Buffer
	code := runBinaryAudit(t.Context(), []string{"--json", "dependency"}, &out, &stderr)
	var doc worldAuditReport
	if err := json.Unmarshal(out.Bytes(), &doc); code != 0 || err != nil || len(doc.Rows) != 1 || len(doc.Rows[0].Binaries) != 1 {
		t.Fatalf("audit %d: %v %s %s", code, err, stderr.String(), out.String())
	}
	m := doc.Rows[0].Binaries[0].Timing
	if m == nil || m.SourceSamples != 1 || m.BinarySamples != 1 || m.Transfer != nil || m.Saved == nil || *m.Saved != m.Source-m.Binary {
		t.Fatalf("invalid local estimate: %s", out.String())
	}
}
