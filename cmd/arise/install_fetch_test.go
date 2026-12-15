package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/fetch"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

func TestFetchPlanActionsUsesVerifiedCachedArtifact(t *testing.T) {
	repository := t.TempDir()
	distdir := t.TempDir()
	packageDir := filepath.Join(repository, "app-misc", "cached")
	if err := os.MkdirAll(packageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := []byte("offline")
	digest := sha512.Sum512(content)
	manifest := "DIST source.tar 7 SHA512 " + hex.EncodeToString(digest[:]) + "\n"
	if err := os.WriteFile(filepath.Join(packageDir, "Manifest"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distdir, "source.tar"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	action := resolve.PkgAction{Atom: mustFetchAtom(t, "app-misc/cached-1"), RepositoryPath: repository, SrcURI: "https://invalid.example/source.tar", MergeType: "source"}
	if err := fetchPlanActions(context.Background(), []resolve.PkgAction{action}, &rebuild.RebuildConfig{DistfilesDir: distdir, Fetcher: &fetch.Fetcher{}}, 4); err != nil {
		t.Fatal(err)
	}
}

func TestFetchPlanActionsRefusesMissingManifestAndBinaryTransport(t *testing.T) {
	action := resolve.PkgAction{Atom: mustFetchAtom(t, "app-misc/missing-1"), RepositoryPath: t.TempDir(), SrcURI: "https://invalid.example/source.tar", MergeType: "source"}
	if err := fetchPlanActions(context.Background(), []resolve.PkgAction{action}, &rebuild.RebuildConfig{DistfilesDir: t.TempDir(), Fetcher: &fetch.Fetcher{}}, 4); err == nil || !strings.Contains(err.Error(), "open Manifest") {
		t.Fatalf("missing Manifest error = %v", err)
	}
	action.MergeType = "binary"
	if err := fetchPlanActions(context.Background(), []resolve.PkgAction{action}, &rebuild.RebuildConfig{DistfilesDir: t.TempDir(), Fetcher: &fetch.Fetcher{}}, 4); err == nil || !strings.Contains(err.Error(), "binary acquisition") {
		t.Fatalf("binary error = %v", err)
	}
}

func TestFetchPlanActionsRunsIndependentDownloadsConcurrently(t *testing.T) {
	content := []byte("payload")
	digest := sha512.Sum512(content)
	var active, maximum atomic.Int32
	release := make(chan struct{})
	var releaseOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		current := active.Add(1)
		defer active.Add(-1)
		for {
			observed := maximum.Load()
			if current <= observed || maximum.CompareAndSwap(observed, current) {
				break
			}
		}
		if current >= 2 {
			releaseOnce.Do(func() { close(release) })
		}
		select {
		case <-release:
		case <-time.After(2 * time.Second):
		}
		_, _ = writer.Write(content)
	}))
	defer server.Close()

	repository := t.TempDir()
	var actions []resolve.PkgAction
	for index := 0; index < 2; index++ {
		name := fmt.Sprintf("source-%d.tar", index)
		packageName := fmt.Sprintf("pkg%d", index)
		packageDir := filepath.Join(repository, "app-misc", packageName)
		if err := os.MkdirAll(packageDir, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := fmt.Sprintf("DIST %s %d SHA512 %s\n", name, len(content), hex.EncodeToString(digest[:]))
		if err := os.WriteFile(filepath.Join(packageDir, "Manifest"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		actions = append(actions, resolve.PkgAction{
			Atom: mustFetchAtom(t, fmt.Sprintf("app-misc/%s-1", packageName)), RepositoryPath: repository,
			SrcURI: server.URL + "/" + name, MergeType: "source",
		})
	}
	if err := fetchPlanActions(context.Background(), actions, &rebuild.RebuildConfig{DistfilesDir: t.TempDir(), Fetcher: &fetch.Fetcher{}}, 2); err != nil {
		t.Fatal(err)
	}
	if maximum.Load() < 2 {
		t.Fatalf("maximum concurrent downloads = %d, want at least 2", maximum.Load())
	}
}

func TestPlanExecutionRequiresWholeStateVerification(t *testing.T) {
	if err := planExecutionVerificationError(&resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified}); err != nil {
		t.Fatalf("verified plan rejected: %v", err)
	}
	for _, result := range []*resolve.ResolveResult{nil, {}, {Verification: resolve.VerificationSkippedNoDeps}} {
		if err := planExecutionVerificationError(result); err == nil {
			t.Fatalf("unverified plan accepted: %#v", result)
		}
	}
}

func mustFetchAtom(t *testing.T, value string) *atom.Atom {
	t.Helper()
	parsed, err := atom.Parse(value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestFetchOnlyReportsEveryPackageAndHonorsManualSources(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("wrong"))
	}))
	defer server.Close()
	distdir, repo := t.TempDir(), t.TempDir()
	var actions []resolve.PkgAction
	for _, name := range []string{"manual", "automatic"} {
		dir := filepath.Join(repo, "cat", name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Manifest"), []byte(fmt.Sprintf("DIST %s.tar 5 SHA512 %x\n", name, sha512.Sum512([]byte("right")))), 0644); err != nil {
			t.Fatal(err)
		}
		actions = append(actions, resolve.PkgAction{Atom: mustFetchAtom(t, "cat/"+name+"-1"), RepositoryPath: repo, SrcURI: server.URL + "/" + name + ".tar"})
	}
	actions[0].Restrict = "fetch"
	err := fetchPlanActions(context.Background(), actions, &rebuild.RebuildConfig{DistfilesDir: distdir, Fetcher: &fetch.Fetcher{}}, 2)
	if err == nil {
		t.Fatal("invalid downloads accepted")
	}
	var out bytes.Buffer
	printCommandError(&out, "arise: fetch-only failed", err, false)
	for _, want := range []string{"cat/manual-1", "cat/automatic-1", filepath.Join(distdir, "manual.tar"), "RESTRICT=fetch", "automatic.tar", fmt.Sprintf("%x", sha512.Sum512([]byte("right"))), fmt.Sprintf("%x", sha512.Sum512([]byte("wrong")))} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
	if requests.Load() != 1 {
		t.Errorf("HTTP requests = %d, want one automatic download", requests.Load())
	}
}

func TestPMSFetchOnlyPolicy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/allowed" {
			t.Errorf("unexpected request for %q", r.URL.Path)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()
	repo := t.TempDir()
	dir := filepath.Join(repo, "cat", "pkg")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Manifest"), []byte(fmt.Sprintf("DIST saved 2 SHA512 %x\n", sha512.Sum512([]byte("ok")))), 0644); err != nil {
		t.Fatal(err)
	}
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			action := resolve.PkgAction{Atom: mustFetchAtom(t, "cat/pkg-1"), EAPI: eapi, RepositoryPath: repo, Restrict: "manual? ( fetch )", UseFlags: map[string]bool{"manual": true}, SrcURI: server.URL + "/forbidden -> saved fetch+" + server.URL + "/allowed -> saved"}
			cfg := rebuild.RebuildConfig{Fetcher: &fetch.Fetcher{}, DistfilesDir: t.TempDir(), GentooMirrors: []string{server.URL}}
			err := fetchPlanAction(t.Context(), action, &cfg)
			if eapi == "7" {
				if err == nil || !strings.Contains(err.Error(), "EAPI") {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(filepath.Join(cfg.DistfilesDir, "saved")); err != nil || string(b) != "ok" {
				t.Fatalf("payload %q %v", b, err)
			}
		})
	}
}

func TestPMSFetchOnlyNofetch(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			for _, custom := range []bool{true, false} {
				base := t.TempDir()
				repo := filepath.Join(base, "repo")
				dir := filepath.Join(repo, "cat", "probe")
				root := filepath.Join(base, "root")
				for _, name := range []string{dir, filepath.Join(repo, "eclass"), root} {
					if err := os.MkdirAll(name, 0755); err != nil {
						t.Fatal(err)
					}
				}
				recipe := "EAPI=" + eapi + "\nSLOT=0\nRESTRICT=fetch\nSRC_URI='manual.tar'\nsrc_install() { die 'unexpected build'; }\n"
				want := "manual.tar"
				if custom {
					recipe += "pkg_nofetch() { eerror \"custom [$A]\"; }\n"
					want = "custom [manual.tar]"
				}
				for name, body := range map[string]string{"probe-1.ebuild": recipe, "Manifest": fmt.Sprintf("DIST manual.tar 2 SHA512 %x\n", sha512.Sum512([]byte("ok")))} {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0644); err != nil {
						t.Fatal(err)
					}
				}
				action := resolve.PkgAction{Atom: mustFetchAtom(t, "cat/probe-1"), EAPI: eapi, Repository: "test", RepositoryPath: repo, SrcURI: "manual.tar", Restrict: "fetch", Slot: "0"}
				var phases, notices []string
				cfg := &rebuild.RebuildConfig{RootDir: root, VdbDir: filepath.Join(root, "var", "db", "pkg"), WorkDirBase: filepath.Join(base, "work"), DistfilesDir: filepath.Join(base, "dist"), PhaseProtocol: true, Fetcher: &fetch.Fetcher{}, OnNotice: func(_, s string) { notices = append(notices, s) }, OnPhaseStart: func(s string) { phases = append(phases, s) }}
				err := fetchPlanActions(t.Context(), []resolve.PkgAction{action}, cfg, 1)
				var manual *fetch.ManualFetchRequiredError
				if !errors.As(err, &manual) || strings.Join(phases, " ") != "pkg_nofetch" || !strings.Contains(strings.Join(notices, " "), want) {
					t.Fatalf("phases %v, notices %v, error %v", phases, notices, err)
				}
				if err := os.WriteFile(filepath.Join(cfg.DistfilesDir, "manual.tar"), []byte("ok"), 0644); err != nil {
					t.Fatal(err)
				}
				if err := fetchPlanActions(t.Context(), []resolve.PkgAction{action}, cfg, 1); err != nil || len(phases) != 1 {
					t.Fatalf("verified file ran hooks: %v %v", err, phases)
				}
			}
		})
	}
}

func TestPMSInheritedMirrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/parent/src.tar" && r.URL.Path != "/child/new.tar" {
			t.Errorf("wrong mirror %s", r.URL.Path)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()
	base := t.TempDir()
	repo := filepath.Join(base, "child")
	for name, content := range map[string]string{
		"parent/profiles/thirdpartymirrors": "project " + server.URL + "/parent\nreplace " + server.URL + "/old\n",
		"child/profiles/thirdpartymirrors":  "replace " + server.URL + "/child\n",
		"child/cat/pkg/Manifest":            fmt.Sprintf("DIST src.tar 2 SHA512 %[1]x\nDIST new.tar 2 SHA512 %[1]x\n", sha512.Sum512([]byte("ok"))),
	} {
		file := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &rebuild.RebuildConfig{Fetcher: &fetch.Fetcher{}, DistfilesDir: t.TempDir(), Repositories: []portage.RepoEntry{{Name: "parent", Location: filepath.Join(base, "parent")}, {Name: "child", Location: repo, Masters: []string{"parent"}}}}
	action := resolve.PkgAction{Atom: mustFetchAtom(t, "cat/pkg-1"), EAPI: "8", Repository: "child", RepositoryPath: repo, SrcURI: "mirror://project/src.tar mirror://replace/new.tar"}
	if err := fetchPlanActions(t.Context(), []resolve.PkgAction{action}, cfg, 1); err != nil {
		t.Fatal(err)
	}
}
