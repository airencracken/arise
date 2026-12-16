//go:build live_portage

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

// Read only. Portage supplies both the expected installed CPVs and the
// license tokens to look up, including inactive branches of LICENSE.
func TestLiveSystemInfo(t *testing.T) {
	const script = `
import json, portage
from pathlib import Path
from portage.dep import use_reduce
from portage.util import grabfile
db = portage.db[portage.root]
installed = set()
licenses = {}
counts = {}
for repo in db["porttree"].dbapi.porttrees:
    root = Path(repo)
    name = (root / "profiles/repo_name").read_text().strip()
    for q in grabfile(str(root / "profiles/info_pkgs")):
        installed.update(map(str, db["vartree"].dbapi.match(q)))
    names = set()
    counts[name] = 0
    for path in (root / "metadata/md5-cache").glob("*/*"):
        if not path.is_file():
            continue
        fields = dict(line.split("=", 1) for line in path.read_text().splitlines() if "=" in line)
        tokens = use_reduce(fields.get("LICENSE", ""), matchall=True, flat=True)
        names.update(x for x in tokens if x != "||")
        counts[name] += 1
    licenses[name] = sorted(names)
print(json.dumps(dict(installed=sorted(installed), licenses=licenses, counts=counts)))
`
	cmd := exec.CommandContext(t.Context(), "python3.14", "-I", "-B", "-c", script)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("Portage: %v: %.1000s", err, stderr.Bytes())
	}
	var want struct {
		Installed []string
		Licenses  map[string][]string
		Counts    map[string]int
	}
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatal(err)
	}
	got, err := infoInstalledPackages()
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if len(want.Installed) == 0 || !slices.Equal(got, want.Installed) {
		t.Fatalf("info packages %v, Portage %v", got, want.Installed)
	}
	total, checks := 0, 0
	for repo, names := range want.Licenses {
		total += want.Counts[repo]
		// Keep each capture comfortably below the pipe capacity.
		for block := range slices.Chunk(names, 16) {
			text, code := captureInfoOutput(t, func() int { return runInfoAssetPaths("license", append([]string{repo}, block...)) })
			paths := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
			if code != 0 || len(paths) != len(block) {
				t.Fatalf("%s license lookup %v exit %d, paths %q", repo, block, code, text)
			}
			for i, path := range paths {
				content, err := os.ReadFile(path)
				if err != nil || len(content) == 0 {
					t.Fatalf("%s: %s: %d bytes, %v", repo, path, len(content), err)
				}
				if !strings.HasSuffix(path, "/licenses/"+block[i]) {
					t.Fatalf("%s: %s returned %s", repo, block[i], path)
				}
			}
			checks += len(block)
		}
	}
	if checks == 0 {
		t.Fatal("no cached LICENSE tokens checked")
	}
	t.Logf("%d installed CPVs matched Portage, %d distinct repository and license pairs found for %d cache entries", len(got), checks, total)
}

// Compare a batch of all names against the source files, including local flags
// whose names also occur in the global list. Use the repository exactly as
// configured so a missing master or unsupported profile cannot pass silently.
func TestLiveUseDescriptions(t *testing.T) {
	repos, err := portage.EffectiveRepositoryPolicyOrder(*portageConfigRoot)
	if err != nil {
		t.Fatal(err)
	}
	var global, local int
	for _, repo := range repos {
		if repo.Location == "" {
			continue
		}
		var keys []string
		var expected []portage.UseDescription
		for _, file := range []string{"use.desc", "use.local.desc"} {
			path := filepath.Join(repo.Location, "profiles", file)
			data, err := os.ReadFile(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				key, description, ok := strings.Cut(line, " - ")
				key, description = strings.TrimSpace(key), strings.TrimSpace(description)
				if !ok || description == "" || strings.Contains(key, ":") != (file == "use.local.desc") {
					t.Fatalf("%s:%d: malformed reference %q", path, i+1, line)
				}
				if file == "use.desc" {
					global++
				} else {
					local++
				}
				keys = append(keys, key)
				expected = append(expected, portage.UseDescription{Query: key, Name: key, Description: description, Path: path, Line: i + 1})
			}
		}
		if len(keys) == 0 {
			continue
		}
		got, err := portage.UseDescriptions(repos, repo.Name, keys)
		if err != nil || len(got) != len(keys) {
			t.Fatalf("%s: %d of %d descriptions: %v", repo.Name, len(got), len(keys), err)
		}
		for i, row := range got {
			if row != expected[i] {
				t.Fatalf("%s: got %+v, want %+v", repo.Name, row, expected[i])
			}
		}
	}
	if global == 0 || local == 0 {
		t.Fatal("need both global and local USE descriptions")
	}
	t.Logf("matched %d global and %d local descriptions, paths and line numbers", global, local)
}
