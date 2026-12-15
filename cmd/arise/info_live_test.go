//go:build live_portage

package main

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"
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
