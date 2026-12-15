//go:build live_portage

package resolve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/metadata"
)

// Compare expression evaluation independently of profile selection. The two
// evaluators receive identical flags. Never source an ebuild to fill a cache miss.
func TestLiveRequiredUse(t *testing.T) {
	repo := os.Getenv("PORTAGE_REPO")
	if repo == "" {
		repo = "/var/db/repos/gentoo"
	}
	digests := metadata.NewEclassDigests(filepath.Join(repo, "eclass"))
	cache := filepath.Join(repo, "metadata", "md5-cache")
	paths, err := filepath.Glob(filepath.Join(cache, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	var input bytes.Buffer
	enc := json.NewEncoder(&input)
	var queries []string
	var answers []bool
	count := map[string]int{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(raw, []byte("REQUIRED_USE=")) {
			continue
		}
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
		eapi := ebuild.HeaderEAPI(string(source))
		if eapi != "7" && eapi != "8" && eapi != "9" {
			continue
		}
		m := metadata.PackageMetadata{EAPI: eapi}
		if !digests.ReadMD5Cache(path, source, &m) {
			t.Fatalf("unverified cache record for %s", cpv)
		}
		if strings.TrimSpace(m.REQUIRED_USE) == "" {
			continue
		}
		parsed, err := depstring.ParseRequiredUse(m.REQUIRED_USE)
		if err != nil {
			t.Fatalf("%s: %v", cpv, err)
		}
		count[eapi]++
		var all, defaults []string
		for _, token := range strings.Fields(m.IUSE) {
			flag := strings.TrimLeft(token, "+-")
			all = append(all, flag)
			if strings.HasPrefix(token, "+") {
				defaults = append(defaults, flag)
			}
		}
		for i, flags := range [][]string{{}, defaults, all} {
			use := make(map[string]bool, len(flags))
			for _, f := range flags {
				use[f] = true
			}
			if err := enc.Encode([]any{eapi, m.REQUIRED_USE, flags}); err != nil {
				t.Fatal(err)
			}
			queries = append(queries, fmt.Sprintf("EAPI %s %s (%s)", eapi, cpv, []string{"none", "defaults", "all"}[i]))
			answers = append(answers, depstring.RequiredUseSatisfied(parsed, use))
		}
	}
	for _, eapi := range []string{"7", "8", "9"} {
		if count[eapi] == 0 {
			t.Fatalf("no EAPI %s expressions", eapi)
		}
		t.Logf("EAPI %s: %d nonempty REQUIRED_USE records", eapi, count[eapi])
	}
	const reference = `
import json, sys
from portage.dep import check_required_use
for line in sys.stdin:
    eapi, expr, use = json.loads(line)
    print(int(bool(check_required_use(expr, set(use or ()), lambda flag: True, eapi=eapi))))
`
	cmd := exec.CommandContext(t.Context(), "python3.14", "-I", "-B", "-c", reference)
	cmd.Stdin = &input
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("Portage comparison: %v: %.1000s", err, stderr.String())
	}
	got := strings.Fields(string(out))
	if len(got) != len(answers) {
		t.Fatalf("Portage returned %d answers for %d queries", len(got), len(answers))
	}
	failures := 0
	for i, want := range got {
		if want != "0" && want != "1" || answers[i] != (want == "1") {
			failures++
			if failures <= 12 {
				t.Errorf("%s: Arise %t, Portage %q", queries[i], answers[i], want)
			}
		}
	}
	t.Logf("%d REQUIRED_USE comparisons, %d differences", len(answers), failures)
}
