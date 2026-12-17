package main

import (
	"crypto/sha512"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/airencracken/arise/internal/fetch"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/docs/compatibility"
	"github.com/airencracken/gentooling/pmscheck"
)

func TestPMSFetchRequests(t *testing.T) {
	for _, tc := range pmscheck.FetchCases() {
		t.Run(tc.EAPI+"/"+tc.Name, func(t *testing.T) {
			var mu sync.Mutex
			var requests []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests = append(requests, r.RequestURI)
				mu.Unlock()
				if r.Method != http.MethodGet {
					t.Errorf("unexpected method %s", r.Method)
				}
				body, ok := tc.Responses[r.RequestURI]
				if !ok {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			bind := func(s string) string { return strings.ReplaceAll(s, "{server}", server.URL) }
			repo, dist := t.TempDir(), t.TempDir()
			write := func(path, body string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
			}
			var manifest strings.Builder
			for name, body := range tc.Manifest {
				fmt.Fprintf(&manifest, "DIST %s %d SHA512 %x\n", name, len(body), sha512.Sum512([]byte(body)))
			}
			write(filepath.Join(repo, "cat/pkg/Manifest"), manifest.String())
			write(filepath.Join(repo, "profiles/thirdpartymirrors"), bind(tc.ThirdPartyMirrors))
			for name, body := range tc.Initial {
				write(filepath.Join(dist, name), body)
			}
			action := resolve.PkgAction{Atom: mustFetchAtom(t, "cat/pkg-1"), RepositoryPath: repo, EAPI: tc.EAPI, UseFlags: maps.Clone(tc.Use), Restrict: tc.Restrict, SrcURI: bind(tc.SrcURI)}
			cfg := rebuild.RebuildConfig{Arch: tc.Arch, Fetcher: &fetch.Fetcher{Client: server.Client()}, DistfilesDir: dist, GentooMirrors: []string{bind(tc.Mirror)}}
			err := fetchPlanAction(t.Context(), action, &cfg)
			var manual *fetch.ManualFetchRequiredError
			switch tc.Outcome {
			case "ok":
				if err != nil {
					t.Error(err)
				}
			case "invalid":
				if err == nil || !strings.Contains(err.Error(), "EAPI") {
					t.Errorf("expected EAPI error, got %v", err)
				}
			case "manual":
				if !errors.As(err, &manual) {
					t.Errorf("expected manual fetch, got %v", err)
				}
			case "failure":
				if err == nil || errors.As(err, &manual) {
					t.Errorf("expected failed download, got %v", err)
				}
			default:
				t.Fatalf("unknown outcome %s", tc.Outcome)
			}
			if !maps.Equal(action.UseFlags, tc.Use) {
				t.Error("modified shared action USE flags")
			}
			mu.Lock()
			t.Logf("requests %q", requests)
			if !slices.Equal(requests, tc.Requests) {
				t.Errorf("want requests %q", tc.Requests)
			}
			mu.Unlock()
			files := map[string]string{}
			entries, err := os.ReadDir(dist)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				name := entry.Name()
				if strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".arise.lock") {
					continue
				}
				b, err := os.ReadFile(filepath.Join(dist, name))
				if err != nil {
					t.Fatal(err)
				}
				files[name] = string(b)
			}
			if !maps.Equal(files, tc.Files) {
				t.Errorf("DISTDIR %q want %q", files, tc.Files)
			}
			switch tc.Name {
			case "full-uri":
				tabletest.Feature(t, tc.EAPI, "Supports SRC_URI arrows?", "Yes")
			case "selective-fetch":
				if tc.EAPI != "7" {
					tabletest.Feature(t, tc.EAPI, "Supports selective URI restrictions?", "Yes")
				}
			}
		})
	}
}

// ARCH can be implicit in the selected profile, even on a non-native host.
func TestPMSFetchTargetArch(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			repo := t.TempDir()
			dir := filepath.Join(repo, "cat/pkg")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "Manifest"), []byte(fmt.Sprintf("DIST target.tar 2 SHA512 %x\n", sha512.Sum512([]byte("ok")))), 0644); err != nil {
				t.Fatal(err)
			}
			flags := map[string]bool{"docs": true}
			action := resolve.PkgAction{Atom: mustFetchAtom(t, "cat/pkg-1"), RepositoryPath: repo, EAPI: api, UseFlags: flags, Restrict: "fetch", SrcURI: "arm64? ( target.tar ) !arm64? ( other.tar )"}
			cfg := rebuild.RebuildConfig{Arch: "arm64", Fetcher: new(fetch.Fetcher), DistfilesDir: t.TempDir()}
			var manual *fetch.ManualFetchRequiredError
			if err := fetchPlanAction(t.Context(), action, &cfg); !errors.As(err, &manual) || manual.Artifact != "target.tar" {
				t.Fatalf("wrong target selection: %v", err)
			}
			if len(flags) != 1 || !flags["docs"] {
				t.Fatal("modified action flags")
			}
		})
	}
}
