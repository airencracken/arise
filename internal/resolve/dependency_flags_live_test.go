//go:build live_portage

package resolve

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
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
	refs, fields := 0, 0
	count := map[string]int{}
	visitLiveCache(t, func(cpv string, m *metadata.PackageMetadata) {
		count[m.EAPI]++
		domain := map[string]bool{}
		for _, u := range implicit {
			domain[u] = true
		}
		for _, u := range strings.Fields(m.IUSE) {
			domain[strings.TrimLeft(u, "+-")] = true
		}
		if err := depstring.ValidateMetadata(domain, m.LICENSE, m.RESTRICT, m.PROPERTIES, m.SRC_URI); err != nil {
			t.Fatalf("%s: %v", cpv, err)
		}
		for class, expr := range map[string]string{
			"DEPEND": m.DEPEND, "BDEPEND": m.BDEPEND, "RDEPEND": m.RDEPEND,
			"IDEPEND": m.IDEPEND, "PDEPEND": m.PDEPEND,
		} {
			if strings.TrimSpace(expr) == "" {
				continue
			}
			fields++
			_, flags, err := depstring.ParseSourceDependencies(expr, m.EAPI, class == "PDEPEND")
			if err == nil {
				err = depstring.CheckDependencyFlags(flags, domain, nil)
			}
			if err != nil {
				t.Fatalf("%s %s: %v", cpv, class, err)
			}
			refs += len(flags)
		}
	})
	t.Logf("packages by EAPI %v, %d fields, %d flag references", count, fields, refs)
	for _, eapi := range []string{"7", "8", "9"} {
		if count[eapi] == 0 {
			t.Errorf("no EAPI %s records", eapi)
		}
	}
	if refs == 0 {
		t.Fatal("no flag references checked")
	}
}

func visitLiveCache(t *testing.T, visit func(string, *metadata.PackageMetadata)) {
	t.Helper()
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
		visit(cpv, &m)
	}
}

// Compare ordered tokens including arrows. Both sides get the same flag
// sets, independently of which flags the active profile would select.
func TestLiveSourceGroups(t *testing.T) {
	var input bytes.Buffer
	enc := json.NewEncoder(&input)
	count := map[string]int{}
	visitLiveCache(t, func(cpv string, m *metadata.PackageMetadata) {
		if !strings.Contains(m.SRC_URI, "(") {
			return
		}
		var all, defaults []string
		for _, raw := range strings.Fields(m.IUSE) {
			name := strings.TrimLeft(raw, "+-")
			all = append(all, name)
			if strings.HasPrefix(raw, "+") {
				defaults = append(defaults, name)
			}
		}
		for _, flags := range [][]string{nil, defaults, all} {
			use := map[string]bool{}
			for _, name := range flags {
				use[name] = true
			}
			tokens := []string{}
			err := depstring.VisitSources(m.SRC_URI, use, func(uri, rename string) error {
				tokens = append(tokens, uri)
				if rename != "" {
					tokens = append(tokens, "->", rename)
				}
				return nil
			})
			if err != nil {
				t.Fatalf("%s: %v", cpv, err)
			}
			if err := enc.Encode([]any{cpv, m.EAPI, m.SRC_URI, flags, tokens}); err != nil {
				t.Fatal(err)
			}
			count[m.EAPI]++
		}
	})
	for _, eapi := range []string{"7", "8", "9"} {
		if count[eapi] == 0 {
			t.Fatalf("no SRC_URI groups for EAPI %s", eapi)
		}
	}
	const reference = `
import json, sys
from portage.dep import use_reduce
failed = 0
for line in sys.stdin:
    cpv, eapi, raw, flags, actual = json.loads(line)
    expected = use_reduce(raw, uselist=set(flags or ()), is_src_uri=True, flat=True, eapi=eapi)
    if expected != actual:
        failed += 1
        if failed <= 10:
            print(cpv, flags, expected[:5], actual[:5])
print(f"{failed} differences")
sys.exit(int(failed > 0))
`
	cmd := exec.CommandContext(t.Context(), "python3.14", "-I", "-B", "-c", reference)
	cmd.Stdin = &input
	out, err := cmd.CombinedOutput()
	t.Logf("SRC_URI comparisons by EAPI %v, %.2000s", count, out)
	if err != nil {
		t.Fatal(err)
	}
}
