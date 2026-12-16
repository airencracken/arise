package vdbrepair

import (
	"crypto/md5"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/oplock"
	"golang.org/x/sys/unix"
)

const cpv = "cat/pkg-1"
const ebuild = "EAPI=8\nRDEPEND=\"${DEPEND}\"\n"
const broken = "\n${DEPEND}\n"
const good = "  cat/lib:2/3=  \n"

func put(t *testing.T, dir, name, value string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0640); err != nil {
		t.Fatal(err)
	}
}

func expect(t *testing.T, dir, key, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, key))
	if err != nil || string(data) != want {
		t.Fatalf("%s=%q, want %q: %v", key, data, want, err)
	}
}

func fixture(t *testing.T, repo bool) Request {
	t.Helper()
	root := t.TempDir()
	r := Request{Root: root, VDB: filepath.Join(root, "var/db/pkg"), Journal: filepath.Join(root, "journal"), Backup: t.TempDir()}
	for _, base := range []string{r.VDB, r.Backup} {
		for key, value := range map[string]string{"CATEGORY": "cat", "PF": "pkg-1", "EAPI": "8", "SLOT": "1/2", "repository": "test", "BUILD_TIME": "123", "COUNTER": "5", "USE": "test", "IUSE": "test", "CONTENTS": "dir /usr 0\n", "pkg-1.ebuild": ebuild, "DEPEND": "cat/healthy:4/5=\n", "RDEPEND": good} {
			put(t, filepath.Join(base, cpv), key, value)
		}
	}
	put(t, r.VDB, cpv+"/RDEPEND", broken)
	if repo {
		r.Backup = ""
		r.Repo = t.TempDir()
		put(t, r.Repo, "profiles/repo_name", "test\n")
		put(t, r.Repo, "cat/pkg/pkg-1.ebuild", ebuild)
		put(t, r.Repo, "metadata/md5-cache/"+cpv, cacheText())
	}
	return r
}

func cacheText() string {
	return fmt.Sprintf("EAPI=8\nSLOT=1/2\nDEPEND=cat/other\nRDEPEND=cat/lib:2=\n_md5_=%x\n", md5.Sum([]byte(ebuild)))
}

func TestRepair(t *testing.T) {
	for _, repo := range []bool{false, true} {
		r := fixture(t, repo)
		doc, err := Plan(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		if len(doc.Actions) != 1 || len(doc.Actions[0].Files) != 1 || (doc.Warning != "") != repo || len(doc.PlanSHA256) != 64 {
			t.Fatalf("bad plan: %+v", doc)
		}
		expect(t, r.VDB, cpv+"/RDEPEND", broken)
		if err := Apply(t.Context(), r, doc.PlanSHA256); err != nil {
			t.Fatal(err)
		}
		want := good
		if repo {
			want = "cat/lib:2=\n"
		}
		expect(t, r.VDB, cpv+"/RDEPEND", want)
		expect(t, r.VDB, cpv+"/DEPEND", "cat/healthy:4/5=\n")
		info, err := os.Stat(filepath.Join(r.VDB, cpv, "RDEPEND"))
		if err != nil || info.Mode().Perm() != 0640 {
			t.Fatalf("file mode changed: %v %v", info, err)
		}
		if next, err := Plan(t.Context(), r); err != nil || len(next.Actions) != 0 {
			t.Fatalf("second plan: %+v %v", next, err)
		}
	}
}

func TestBackupMustMatchBuild(t *testing.T) {
	for _, key := range []string{"PF", "CATEGORY", "SLOT", "repository", "EAPI", "BUILD_ID", "USE", "IUSE", "BUILD_TIME", "COUNTER", "CONTENTS", "pkg-1.ebuild", "ARISE_PHASE_ENV_ABI"} {
		t.Run(key, func(t *testing.T) {
			r := fixture(t, false)
			put(t, r.Backup, cpv+"/"+key, "changed")
			if _, err := Plan(t.Context(), r); err == nil {
				t.Fatal("accepted mismatched backup")
			}
		})
	}
}

func TestRejectUnusableCache(t *testing.T) {
	for name, text := range map[string]string{
		"duplicate":   cacheText() + "RDEPEND=cat/extra\n",
		"incomplete":  cacheText() + "_arise_incomplete_metadata_=true\n",
		"slot":        strings.ReplaceAll(cacheText(), "1/2", "1/3"),
		"eapi":        strings.ReplaceAll(cacheText(), "EAPI=8", "EAPI=7"),
		"fingerprint": strings.ReplaceAll(cacheText(), "_md5_=", "_md5_=0"),
		"truncated":   strings.TrimSpace(cacheText()),
		"empty":       strings.ReplaceAll(cacheText(), "cat/lib:2=", ""),
		"missing":     strings.ReplaceAll(cacheText(), "RDEPEND=", "PDEPEND="),
		"shell":       strings.ReplaceAll(cacheText(), "cat/lib:2=", "$(vala_depend)"),
		"invalid":     strings.ReplaceAll(cacheText(), "cat/lib:2=", "|| ( cat/bad"),
		"bound":       strings.ReplaceAll(cacheText(), "cat/lib:2=", "cat/lib:2/3="),
	} {
		t.Run(name, func(t *testing.T) {
			r := fixture(t, true)
			put(t, r.Repo, "metadata/md5-cache/"+cpv, text)
			if _, err := Plan(t.Context(), r); err == nil {
				t.Fatal("accepted unsafe cache")
			}
		})
	}
}

func TestRefuseUnsafeReconstruction(t *testing.T) {
	for _, key := range []string{"profiles/repo_name", "cat/pkg/pkg-1.ebuild", "binding", "link", "outside", "unknown", "journal"} {
		t.Run(key, func(t *testing.T) {
			r := fixture(t, true)
			switch key {
			case "binding":
				put(t, r.VDB, cpv+"/RDEPEND", "cat/lib:2/3= "+broken)
			case "link":
				alias := filepath.Join(r.Root, "link")
				if err := os.Symlink(r.Repo, alias); err != nil {
					t.Fatal(err)
				}
				r.Repo = alias
			case "outside":
				r.Root = t.TempDir()
			case "unknown":
				r.Targets = []string{"cat/pkg-99"}
			case "journal":
				r.Journal = r.VDB
			default:
				put(t, r.Repo, key, "other")
			}
			if _, err := Plan(t.Context(), r); err == nil {
				t.Fatal("accepted unsafe source or target")
			}
		})
	}
}

func TestRefuseDriftAndActiveTransactions(t *testing.T) {
	for _, change := range []string{"donor", "bytes", "identity", "healthy", "lock", "journal", "second field"} {
		t.Run(change, func(t *testing.T) {
			r := fixture(t, false)
			doc, err := Plan(t.Context(), r)
			if err != nil {
				t.Fatal(err)
			}
			want := broken
			switch change {
			case "donor":
				put(t, r.Backup, cpv+"/RDEPEND", "cat/different\n")
			case "bytes":
				want = broken + " "
				put(t, r.VDB, cpv+"/RDEPEND", want)
			case "identity":
				for _, base := range []string{r.Backup, r.VDB} {
					put(t, base, cpv+"/COUNTER", "6")
				}
			case "healthy":
				put(t, r.VDB, cpv+"/DEPEND", "cat/changed")
			case "lock":
				// An OFD lock conflicts with this process's own POSIX lock as a separate Portage process would.
				lock, err := os.OpenFile(oplock.PortageLockPath(r.VDB), os.O_CREATE|os.O_RDWR, 0600)
				if err != nil {
					t.Fatal(err)
				}
				defer lock.Close()
				if err := unix.FcntlFlock(lock.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK}); err != nil {
					t.Fatal(err)
				}
			case "journal":
				j, err := journal.Begin(r.Journal, r.Root)
				if err != nil {
					t.Fatal(err)
				}
				defer j.Rollback()
			case "second field":
				put(t, r.VDB, cpv+"/DEPEND", broken)
				put(t, r.Backup, cpv+"/DEPEND", "$(false)")
			}
			if err := Apply(t.Context(), r, doc.PlanSHA256); err == nil {
				t.Fatal("unexpected repair")
			}
			expect(t, r.VDB, cpv+"/RDEPEND", want)
		})
	}
}

func TestRequiredUseAndExplicitIUseReconstruction(t *testing.T) {
	r := fixture(t, true)
	put(t, r.VDB, cpv+"/RDEPEND", good)
	put(t, r.VDB, cpv+"/REQUIRED_USE", "${PYTHON_REQUIRED_USE}")
	put(t, r.Repo, "metadata/md5-cache/"+cpv, cacheText()+"IUSE=test +arch arch_two test\nREQUIRED_USE=^^ ( test arch )\n")
	doc, err := Plan(t.Context(), r)
	if err != nil || len(doc.Actions) != 1 || len(doc.Actions[0].Files) != 1 || doc.Actions[0].Files["REQUIRED_USE"] == "" {
		t.Fatalf("default: %+v %v", doc, err)
	}
	r.RestoreIUse = true
	if _, err := Plan(t.Context(), r); err == nil {
		t.Fatal("unscoped IUSE repair accepted")
	}
	r.Targets = []string{cpv}
	if err := Apply(t.Context(), r, doc.PlanSHA256); err == nil {
		t.Fatal("old approval accepted")
	}
	doc, err = Plan(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(t.Context(), r, doc.PlanSHA256); err != nil {
		t.Fatal(err)
	}
	expect(t, r.VDB, cpv+"/IUSE", "test +arch arch_two\n")
	expect(t, r.VDB, cpv+"/USE", "test")
	expect(t, r.VDB, cpv+"/REQUIRED_USE", "^^ ( test arch )\n")
	expect(t, r.VDB, cpv+"/RDEPEND", good)
	if again, err := Plan(t.Context(), r); err != nil || len(again.Actions) != 0 {
		t.Fatalf("second plan: %+v %v", again, err)
	}
}

func TestRefuseUnsafeDeclarations(t *testing.T) {
	for _, text := range []string{"IUSE=test $(false)", "IUSE=other", "IUSE=-test", "IUSE=test +flag -flag", "IUSE=test +"} {
		r := fixture(t, true)
		r.RestoreIUse, r.Targets = true, []string{cpv}
		put(t, r.VDB, cpv+"/REQUIRED_USE", "${BAD}")
		put(t, r.Repo, "metadata/md5-cache/"+cpv, cacheText()+"REQUIRED_USE=ok\n"+text+"\n")
		if _, err := Plan(t.Context(), r); err == nil {
			t.Fatalf("accepted %s", text)
		}
		expect(t, r.VDB, cpv+"/IUSE", "test")
	}
}

func TestRefuseInvalidRequiredUseReplacement(t *testing.T) {
	r := fixture(t, false)
	put(t, r.VDB, cpv+"/REQUIRED_USE", "${BAD}")
	put(t, r.Backup, cpv+"/REQUIRED_USE", "cat/pkg")
	if _, err := Plan(t.Context(), r); err == nil || !strings.Contains(err.Error(), "REQUIRED_USE") {
		t.Fatalf("invalid replacement: %v", err)
	}
}

func TestRestoreLostDependencyFromMatchingBackup(t *testing.T) {
	for _, mode := range []string{"absent", "truncated"} {
		t.Run(mode, func(t *testing.T) {
			r := fixture(t, false)
			path := filepath.Join(r.VDB, cpv, "RDEPEND")
			if mode == "absent" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				put(t, r.VDB, cpv+"/RDEPEND", "")
			}
			scan, err := Plan(t.Context(), r)
			if err != nil || len(scan.Actions) != 0 {
				t.Fatalf("untargeted restoration: %+v %v", scan, err)
			}
			r.Targets = []string{cpv}
			doc, err := Plan(t.Context(), r)
			if err != nil || len(doc.Actions) != 1 || doc.Actions[0].Files["RDEPEND"] != good {
				t.Fatalf("lost requirement: %+v %v", doc, err)
			}
			put(t, r.VDB, cpv+"/RDEPEND", "  \n")
			if Apply(t.Context(), r, doc.PlanSHA256) == nil {
				t.Fatal("stale approval permitted")
			}
			if mode == "absent" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				put(t, r.VDB, cpv+"/RDEPEND", "")
			}
			if err := Apply(t.Context(), r, doc.PlanSHA256); err != nil {
				t.Fatal(err)
			}
			expect(t, r.VDB, cpv+"/RDEPEND", good)
			after, err := Plan(t.Context(), r)
			if err != nil || len(after.Actions) != 0 {
				t.Fatalf("retry: %+v %v", after, err)
			}
		})
	}
}

func TestRejectStaleEclassRepair(t *testing.T) {
	r := fixture(t, true)
	const original = "RDEPEND=cat/lib:2=\n"
	put(t, r.Repo, "eclass/common.eclass", original)
	put(t, r.Repo, "metadata/md5-cache/"+cpv, cacheText()+fmt.Sprintf("_eclasses_=common\t%x\n", md5.Sum([]byte(original))))
	doc, err := Plan(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	put(t, r.Repo, "eclass/common.eclass", "RDEPEND=cat/other\n")
	if _, err := Plan(t.Context(), r); err == nil {
		t.Error("planned repair from stale eclass metadata")
	}
	if err := Apply(t.Context(), r, doc.PlanSHA256); err == nil {
		t.Error("applied repair after eclass change")
	}
	expect(t, r.VDB, cpv+"/RDEPEND", broken)
}

func TestPMSRepairAtomGrammar(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			r := fixture(t, false)
			for _, base := range []string{r.VDB, r.Backup} {
				put(t, base, cpv+"/EAPI", api+"\n")
				put(t, base, cpv+"/pkg-1.ebuild", "EAPI="+api+"\n")
			}
			const bad = "off?( cat/other )"
			put(t, r.VDB, cpv+"/RDEPEND", bad)
			doc, err := Plan(t.Context(), r)
			if err != nil || len(doc.Actions) != 1 || len(doc.Actions[0].Files) != 1 {
				t.Fatalf("preview: %+v, %v", doc, err)
			}
			expect(t, r.VDB, cpv+"/RDEPEND", bad)
			for _, expr := range []string{"off? ( cat/lib[x]:0 )", "=cat/lib-1.*", "|| ( cat/other cat/lib:2/3= )"} {
				put(t, r.Backup, cpv+"/RDEPEND", expr)
				if _, err := Plan(t.Context(), r); err == nil || !strings.Contains(err.Error(), "RDEPEND") {
					t.Errorf("backup %q: %v", expr, err)
				}
				if err := Apply(t.Context(), r, doc.PlanSHA256); err == nil {
					t.Fatal("applied changed, invalid backup")
				}
				expect(t, r.VDB, cpv+"/RDEPEND", bad)
			}
			put(t, r.Backup, cpv+"/RDEPEND", good)
			if err := Apply(t.Context(), r, doc.PlanSHA256); err != nil {
				t.Fatal(err)
			}
			expect(t, r.VDB, cpv+"/RDEPEND", good)
		})
	}
}
