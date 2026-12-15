//go:build live_portage

package resolve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
)

func TestLiveDependencyFlags(t *testing.T) {
	cfg, err := portage.LoadEffectiveConfig("/etc/portage")
	if err != nil {
		t.Fatal(err)
	}
	implicit := cfg.ImplicitIUSE()
	repo := os.Getenv("PORTAGE_REPO")
	if repo == "" {
		repo = "/var/db/repos/gentoo"
	}
	cache := filepath.Join(repo, "metadata/md5-cache")
	paths, err := filepath.Glob(filepath.Join(cache, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	digests := metadata.NewEclassDigests(filepath.Join(repo, "eclass"))
	refs, fields := 0, 0
	count := map[string]int{}
	for _, path := range paths {
		cpv, err := filepath.Rel(cache, path)
		if err != nil {
			t.Fatal(err)
		}
		cat, pn, _, err := metadata.ParseCPV(cpv)
		if err != nil {
			t.Fatal(err)
		}
		source, err := os.ReadFile(filepath.Join(repo, cat, pn, filepath.Base(path)+".ebuild"))
		if err != nil {
			t.Fatal(err)
		}
		m := metadata.PackageMetadata{EAPI: ebuild.HeaderEAPI(string(source))}
		if m.EAPI != "7" && m.EAPI != "8" && m.EAPI != "9" {
			continue
		}
		if !digests.ReadMD5Cache(path, source, &m) {
			t.Fatalf("%s: stale or invalid md5-cache", cpv)
		}
		count[m.EAPI]++
		domain := map[string]bool{}
		for _, u := range implicit {
			domain[u] = true
		}
		for _, u := range strings.Fields(m.IUSE) {
			domain[strings.TrimLeft(u, "+-")] = true
		}
		for class, expr := range map[string]string{
			"DEPEND": m.DEPEND, "BDEPEND": m.BDEPEND, "RDEPEND": m.RDEPEND,
			"IDEPEND": m.IDEPEND, "PDEPEND": m.PDEPEND,
		} {
			if strings.TrimSpace(expr) == "" {
				continue
			}
			fields++
			node, err := depstring.Parse(expr)
			if err != nil {
				t.Fatalf("%s %s: %v", cpv, class, err)
			}
			flags, err := depstring.DependencyFlags(node, m.EAPI, true, class == "PDEPEND")
			if err == nil {
				err = depstring.CheckDependencyFlags(flags, domain, nil)
			}
			if err != nil {
				t.Fatalf("%s %s: %v", cpv, class, err)
			}
			refs += len(flags)
		}
	}
	t.Logf("packages by EAPI %v, %d fields, %d flag references", count, fields, refs)
	for _, eapi := range []string{"7", "8", "9"} {
		if count[eapi] == 0 {
			t.Errorf("no EAPI %s records in %s", eapi, cache)
		}
	}
	if refs == 0 {
		t.Fatal("no flag references checked")
	}
}
