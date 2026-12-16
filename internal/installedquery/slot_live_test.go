//go:build live_portage

package installedquery

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"testing"

	"github.com/airencracken/arise/internal/atom"
)

// Compare installed providers without loading the target's configuration,
// running its programs or evaluating ebuilds. The two reference libraries
// rank the same CPVs independently of Arise's version and atom parsers.
func TestCompareSlotBindings(t *testing.T) {
	db := os.Getenv("PMS_VDB")
	if db == "" {
		db = "/var/db/pkg"
	}
	const reference = `
from collections import defaultdict
from pathlib import Path
import json,sys,portage,pkgcore
from portage.versions import best,cpv_getkey
from pkgcore.ebuild.cpv import VersionedCPV

db = Path(sys.argv[1])
groups = defaultdict(list)
slots = {}
for category in db.iterdir():
    if category.name.startswith(".") or category.is_symlink() or not category.is_dir():
        continue
    for package in category.iterdir():
        if package.name.startswith(".") or package.is_symlink() or not package.is_dir():
            continue
        cpv = package.relative_to(db).as_posix()
        cp = cpv_getkey(cpv)
        if not cp or cp != VersionedCPV(cpv).key:
            raise ValueError(f"cannot agree on package name for {cpv}")
        slot, _, sub = (package / "SLOT").read_text().strip().partition("/")
        slots[cpv] = slot + "/" + (sub or slot)
        for query in (cp + ":=", cp + ":" + slot + "="):
            groups[query].append(cpv)
rows = []
for query, choices in sorted(groups.items()):
    rows.append(dict(atom=query, count=len(choices), portage=slots[best(choices)],
                     pkgcore=slots[max(choices,key=VersionedCPV)]))
json.dump(dict(portage=portage.VERSION, pkgcore=pkgcore.__version__, rows=rows),sys.stdout)
`
	cmd := exec.CommandContext(t.Context(), "python3.14", "-I", "-B", "-c", reference, db)
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("rank installed versions: %v\n%s", err, &diagnostics)
	}
	var report struct {
		Portage, Pkgcore string
		Rows             []struct {
			Atom, Portage, Pkgcore string
			Count                  int
		}
	}
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Rows) == 0 {
		t.Fatalf("no installed packages in %s", db)
	}
	multiple := 0
	for _, r := range report.Rows {
		if r.Count > 1 {
			multiple++
		}
		query, err := atom.ParsePackageAtom(r.Atom)
		if err != nil {
			t.Fatal(err)
		}
		slot, sub, err := BestSlot(db, query, nil)
		if err != nil {
			t.Error(err)
			continue
		}
		if got := slot + "/" + sub; got != r.Portage || got != r.Pkgcore {
			t.Errorf("%s: Arise %s, Portage %s, pkgcore %s", r.Atom, got, r.Portage, r.Pkgcore)
		}
	}
	t.Logf("%d bindings (%d with multiple providers), Portage %s and pkgcore %s", len(report.Rows), multiple, report.Portage, report.Pkgcore)
}
