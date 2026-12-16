//go:build live_portage

package repositoryquery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
)

// Compare the same cached metadata, even for versions rejected by keywords.
// Neither an absent cache nor a skipped reference implementation is a pass.
func TestLiveProfileVisibility(t *testing.T) {
	root := os.Getenv("ARISE_PROFILE_ROOT")
	if root == "" {
		root = "/"
	}
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "etc/portage")
	cfg, err := portage.LoadEffectiveConfigWithEnvironment(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	repos, err := portage.EffectiveRepositoryPolicyOrder(config)
	if err != nil {
		t.Fatal(err)
	}
	var input bytes.Buffer
	enc := json.NewEncoder(&input)
	bulk := scanRequiredUse(cfg)
	for _, repo := range repos {
		cache := filepath.Join(repo.Location, "metadata", "md5-cache")
		if _, err := os.Stat(cache); os.IsNotExist(err) {
			t.Logf("%s has no md5-cache", repo.Name)
			continue
		}
		err := filepath.WalkDir(cache, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			cpv, err := filepath.Rel(cache, path)
			if err != nil || strings.Count(cpv, "/") != 1 {
				return err
			}
			return encodeProfileRecord(enc, cfg, bulk, repo.Name, cpv, path)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if input.Len() == 0 {
		t.Fatal("no supported records in configured repositories")
	}

	cmd := exec.CommandContext(t.Context(), "python3.14", "-B", "testdata/profile.py", root, cfg.MakeConf["ARCH"])
	if os.Getenv("ARISE_COMPARE_PKGCORE") == "1" {
		cmd.Args = append(cmd.Args, "--pkgcore")
	}
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8", "HOME=" + t.TempDir(), "ROOT=" + root, "PORTAGE_CONFIGROOT=" + root}
	cmd.Stdin = &input
	out, err := cmd.CombinedOutput()
	t.Logf("\n%s", out)
	if err != nil {
		t.Fatal(err)
	}
}

func encodeProfileRecord(enc *json.Encoder, cfg *portage.Config, bulk requiredUseFilter, repo, cpv, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	m, err := metadata.ParseCacheEntry(cpv, data)
	if err != nil {
		return err
	}
	if m.EAPI != "7" && m.EAPI != "8" && m.EAPI != "9" {
		return nil
	}
	m.Repository = repo
	arch := cfg.MakeConf["ARCH"]
	slot := sourceSlot(m)
	status := cfg.KeywordStatusFor(cpv, slot, repo, m.KEYWORDS, arch)
	var required *bool
	if m.REQUIRED_USE != "" {
		ok := sourceUseMatches(nil, m, cfg, slot, arch, true)
		if bulk(m, m.Key(), cpv, slot, status.Stable) != ok {
			return fmt.Errorf("%s::%s: bulk and single REQUIRED_USE decisions differ", cpv, repo)
		}
		required = &ok
	}
	return enc.Encode([]any{path, repo, cpv, m.EAPI, status.Accepted, status.Stable, required})
}
