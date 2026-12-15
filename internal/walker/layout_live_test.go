//go:build live_portage

package walker

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

// Compare source paths and update files without sourcing ebuilds. Keep
// repository identities separate even when one shadows another.
func TestLiveRepositoryLayout(t *testing.T) {
	const script = `
import json, os, portage
from portage.update import grab_updates, parse_updates
db = portage.db[portage.root]["porttree"].dbapi
results = {}
for root in db.porttrees:
    packages = [str(p) for cp in db.cp_all(trees=[root]) for p in db.cp_list(cp, mytree=root)]
    updates = {}
    directory = os.path.join(root, "profiles", "updates")
    if os.path.isdir(directory):
        for path, _, content in grab_updates(directory):
            commands, errors = parse_updates(content)
            if errors:
                raise ValueError((path, errors))
            if commands:
                updates[os.path.basename(path)] = [" ".join(map(str, c)) for c in commands]
    results[root] = dict(packages=sorted(packages), updates=updates)
print(json.dumps(results))
`
	var stderr bytes.Buffer
	cmd := exec.CommandContext(t.Context(), "python3.14", "-I", "-B", "-c", script)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("Portage: %v: %.1000s", err, stderr.Bytes())
	}
	var expected map[string]struct {
		Packages []string
		Updates  map[string][]string
	}
	if err := json.Unmarshal(out, &expected); err != nil {
		t.Fatal(err)
	}
	entries, err := portage.ReadEffectiveReposConf("/etc/portage")
	if err != nil {
		t.Fatal(err)
	}
	var roots []string
	for dir := range expected {
		if !filepath.IsAbs(dir) {
			t.Fatalf("invalid Portage root %q", dir)
		}
		roots = append(roots, filepath.Join(dir, "metadata/md5-cache"))
	}
	entries = RepositoryEntries(roots, entries)
	total, updates := 0, 0
	for dir, want := range expected {
		name := repositoryName(dir)
		dirs, err := portage.RepositoryLookupDirectories(entries, name)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		if err := walkSources(t.Context(), dir, dirs, func(file sourceFile) error {
			got = append(got, file.category+"/"+file.pn+"-"+file.version)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		slices.Sort(got)
		compareLayout(t, name, got, want.Packages)
		commands, err := portage.ReadRepositoryUpdates(dir)
		if err != nil {
			t.Fatal(err)
		}
		files := map[string][]string{}
		for _, cmd := range commands {
			line := strings.Join([]string{cmd.Kind, cmd.Package, cmd.Destination}, " ")
			if cmd.Kind == "slotmove" {
				line = strings.Join([]string{cmd.Kind, cmd.Package, cmd.OldSlot, cmd.NewSlot}, " ")
			}
			files[cmd.Source] = append(files[cmd.Source], line)
		}
		if len(files) != len(want.Updates) {
			t.Errorf("%s: %d update files, Portage %d", name, len(files), len(want.Updates))
		}
		for filename, lines := range want.Updates {
			compareLayout(t, filepath.Join(name, filename), files[filename], lines)
		}
		t.Logf("%s: %d versions, %d updates", name, len(got), len(commands))
		total += len(got)
		updates += len(commands)
	}
	if total == 0 || updates == 0 {
		t.Fatal("missing package or update coverage")
	}
	t.Logf("%d versions and %d updates across %d configured trees", total, updates, len(expected))
}

func compareLayout(t *testing.T, name string, got, want []string) {
	t.Helper()
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Errorf("%s entry %d: %q, Portage %q", name, i+1, got[i], want[i])
			return
		}
	}
	if len(got) != len(want) {
		t.Errorf("%s: %d entries, Portage %d", name, len(got), len(want))
	}
}
