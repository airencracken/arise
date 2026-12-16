//go:build live_portage

package repositoryquery

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/gentooling"
)

// Compare the two metadata readers and their effective flags even for
// keyword-masked versions. TestLiveProfileVisibility checks the query side
// independently against Portage on the same repository caches.
func TestLiveProfileInspection(t *testing.T) {
	root := os.Getenv("ARISE_PROFILE_ROOT")
	if root == "" {
		root = "/"
	}
	dir, err := filepath.Abs(filepath.Join(root, "etc/portage"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := portage.LoadEffectiveConfigWithEnvironment(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	paths := gentooling.DefaultSystemPaths("/")
	if paths.ConfigRoot != dir {
		paths.ShippedReposConf = ""
	}
	paths.ConfigRoot = dir
	paths.ReposConf = filepath.Join(dir, "repos.conf")
	paths.ActiveProfile = filepath.Join(dir, "make.profile")
	policy, err := gentooling.ReadEffectiveConfig(t.Context(), paths, gentooling.ConfigOptions{})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := gentooling.SystemSnapshot{Config: policy}
	counts := map[string]int{"7": 0, "8": 0, "9": 0}
	delta := 0
	for _, repo := range policy.Repositories {
		if _, err := os.Stat(filepath.Join(repo.Location, "metadata", "md5-cache")); os.IsNotExist(err) {
			t.Logf("%s has no md5-cache", repo.Name)
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		inv, err := gentooling.ReadRepositoryCandidates(t.Context(), []gentooling.Repository{repo}, gentooling.CandidateOptions{Integrity: gentooling.RequireComplete})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range inv.Candidates {
			if _, supported := counts[c.EAPI]; !supported {
				continue
			}
			data, err := os.ReadFile(c.MetadataPath)
			if err != nil {
				t.Fatal(err)
			}
			m, err := metadata.ParseCacheEntry(c.ID.CPV(), data)
			if err != nil {
				t.Fatal(err)
			}
			if m.REQUIRED_USE != c.RequiredUse || m.EAPI != c.EAPI {
				t.Fatalf("different metadata for %s", c.MetadataPath)
			}
			if c.RequiredUse == "" {
				continue
			}
			m.Repository = repo.Name
			want := sourceUseMatches(nil, m, cfg, sourceSlot(m), cfg.MakeConf["ARCH"], true)
			snapshot.Candidates.Candidates = []gentooling.RepositoryCandidate{c}
			got, err := snapshot.EvaluateCandidate(t.Context(), c.ID)
			if err != nil {
				t.Fatal(err)
			}
			accepted := true
			for _, ev := range got.Visibility.Evidence {
				if ev.Kind == "required-use" {
					accepted = false
				}
			}
			if want != accepted {
				delta++
				if delta < 30 {
					t.Logf("%s resolver=%v inspect=%v %s", c.ID.CPV(), want, accepted, c.RequiredUse)
				}
			}
			counts[c.EAPI]++
		}
	}
	for _, api := range []string{"7", "8", "9"} {
		if counts[api] == 0 {
			t.Errorf("no EAPI %s constraints", api)
		}
	}
	t.Logf("REQUIRED_USE comparisons by EAPI %v, %d differences", counts, delta)
	if delta != 0 {
		t.Fail()
	}
}
