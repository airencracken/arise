//go:build live_portage

package phaseproto

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
)

// Exercise the uncached path against independently generated Gentoo md5-dict
// records. Sample across the alphabet and include the largest record per EAPI.
func TestLiveMetadataCache(t *testing.T) {
	root := os.Getenv("PORTAGE_REPO")
	if root == "" {
		root = "/var/db/repos/gentoo"
	}
	name, err := os.ReadFile(filepath.Join(root, "profiles/repo_name"))
	if err != nil || strings.TrimSpace(string(name)) != "gentoo" {
		t.Fatalf("expected a Gentoo tree at %s: %v", root, err)
	}
	repos := []portage.RepoEntry{{Name: "gentoo", Location: root}}
	digests := metadata.NewEclassDigests(filepath.Join(root, "eclass"))
	dir := filepath.Join(root, "metadata/md5-cache")
	paths, err := filepath.Glob(filepath.Join(dir, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	byLevel := map[string][]string{}
	largest := map[string]string{}
	sizes := map[string]int{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(raw), "\n") {
			if level, ok := strings.CutPrefix(line, "EAPI="); ok {
				byLevel[level] = append(byLevel[level], path)
				if len(raw) > sizes[level] {
					sizes[level] = len(raw)
					largest[level] = path
				}
				break
			}
		}
	}
	for _, level := range []string{"7", "8", "9"} {
		t.Run(level, func(t *testing.T) {
			paths := byLevel[level]
			const n = 24
			if len(paths) < n {
				t.Fatalf("only %d records available", len(paths))
			}
			sample := []string{largest[level]}
			for i := 0; len(sample) < n; i++ {
				path := paths[i*len(paths)/n]
				if path != largest[level] {
					sample = append(sample, path)
				}
			}
			for _, path := range sample {
				cpv, err := filepath.Rel(dir, path)
				if err != nil {
					t.Fatal(err)
				}
				t.Run(cpv, func(t *testing.T) {
					category, pkg, version, err := metadata.ParseCPV(cpv)
					if err != nil {
						t.Fatal(err)
					}
					raw, err := os.ReadFile(filepath.Join(root, category, pkg, filepath.Base(path)+".ebuild"))
					if err != nil {
						t.Fatal(err)
					}
					source := metadata.PackageMetadata{Category: category, Package: pkg, Version: version, Repository: "gentoo", RepositoryPath: root, EAPI: ebuild.HeaderEAPI(string(raw))}
					ref := source
					if !digests.ReadMD5Cache(path, raw, &ref) {
						t.Fatal("stale or invalid reference cache")
					}
					got, err := EvaluateMetadata(t.Context(), &source, repos)
					if err != nil {
						t.Fatal(err)
					}
					if metadata.SourceFingerprint(ref.Unknown) != metadata.SourceFingerprint(got.Unknown) {
						t.Error("cached and evaluated source fingerprints differ")
					}
					for _, key := range strings.Fields("EAPI SLOT DEPEND RDEPEND BDEPEND IDEPEND PDEPEND IUSE REQUIRED_USE LICENSE PROPERTIES RESTRICT DEFINED_PHASES INHERITED KEYWORDS DESCRIPTION HOMEPAGE SRC_URI") {
						a, b := strings.Fields(got.Unknown[key]), strings.Fields(ref.Unknown[key])
						if key == "INHERITED" {
							b = strings.Fields(ref.INHERITED)
						}
						if key == "DEFINED_PHASES" || key == "INHERITED" || key == "IUSE" {
							slices.Sort(a)
							slices.Sort(b)
						}
						if !slices.Equal(a, b) {
							t.Errorf("%s differs: got %.240q, want %.240q", key, strings.Join(a, " "), strings.Join(b, " "))
						}
					}
				})
			}
		})
	}
}
