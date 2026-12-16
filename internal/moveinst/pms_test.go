package moveinst

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/arise/internal/worldmaint"
)

func TestPMSVersionedSlotMoves(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			root := t.TempDir()
			db, repo := filepath.Join(root, "var/db/pkg"), filepath.Join(root, "repo")
			writeUpdate(t, repo, `
move cat/old cat/lib
slotmove >=cat/lib-1.90 0 2
slotmove =cat/lib-2.0* 2 3
slotmove ~cat/lib-2.0_rc1 3 4
slotmove cat/abi 1 2
slotmove cat/option[ssl] 0 1
`)
			if err := os.WriteFile(filepath.Join(repo, "profiles/eapi"), []byte(eapi+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
			for _, v := range []string{"1.89", "1.90", "2.0", "2.01", "2.0_rc1-r2"} {
				writeInstalled(t, db, "cat/old-"+v, "0/abi", "gentoo", nil)
			}
			writeInstalled(t, db, "cat/abi-1", "1/1", "gentoo", nil)
			writeInstalled(t, db, "cat/consumer-1", "0", "gentoo", map[string]string{"RDEPEND": "cat/abi:1/1= cat/abi:1/abc= cat/old:0"})
			writeInstalled(t, db, "cat/option-1", "0", "gentoo", map[string]string{"IUSE": "ssl", "USE": "ssl"})
			writeInstalled(t, db, "cat/option-2", "0", "gentoo", map[string]string{"IUSE": "ssl"})
			repos := []Repository{{Name: "gentoo", Root: repo, Master: true}}
			report, err := Check(db, repos)
			if err != nil {
				t.Fatal(err)
			}
			if err := Apply(report.Actions, ApplyConfig{RootDir: root, VDBRoot: db, JournalDir: filepath.Join(root, "journal")}); err != nil {
				t.Fatal(err)
			}
			for file, want := range map[string]string{
				"cat/lib-1.89/SLOT": "0/abi", "cat/lib-1.90/SLOT": "2/abi", "cat/lib-2.0/SLOT": "3/abi", "cat/lib-2.01/SLOT": "2/abi",
				"cat/lib-2.0_rc1-r2/SLOT": "4/abi", "cat/abi-1/SLOT": "2",
				"cat/option-1/SLOT": "1", "cat/option-2/SLOT": "0",
				"cat/consumer-1/RDEPEND": "cat/abi:2/2= cat/abi:2/abc= cat/lib:0",
			} {
				data, err := os.ReadFile(filepath.Join(db, file))
				if err != nil || strings.TrimSpace(string(data)) != want {
					t.Errorf("%s = %q, want %q (%v)", file, data, want, err)
				}
			}
			again, err := Check(db, repos)
			if err != nil || len(again.Actions) != 0 {
				t.Fatalf("not idempotent: %v %v", again, err)
			}
		})
	}
}

func TestPMSUpdateFiles(t *testing.T) {
	for _, eapi := range []string{"0", "7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			repo := t.TempDir()
			writeUpdate(t, repo, "move cat/first cat/second\nmove cat/second cat/third\n")
			profiles := filepath.Join(repo, "profiles")
			if eapi != "0" {
				if err := os.WriteFile(filepath.Join(profiles, "eapi"), []byte(eapi+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			for name, body := range map[string]string{".hidden": "broken", "0Q-2026": "move cat/other cat/nonquarter", "2Q-2026": "move cat/third cat/final", "latest": "move cat/final cat/current"} {
				if err := os.WriteFile(filepath.Join(profiles, "updates", name), []byte(body+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink("..", filepath.Join(profiles, "updates", "linked-directory")); err != nil {
				t.Fatal(err)
			}
			packages := []vdb.Package{{Category: "cat", Package: "first", Version: "1"}, {Category: "cat", Package: "other", Version: "1"}}
			moves, err := PendingMoves(packages, []Repository{{Name: "gentoo", Root: repo, Master: true}})
			if err != nil {
				t.Fatal(err)
			}
			if eapi == "7" || eapi == "0" {
				if len(moves) != 1 || moves["cat/first-1"] != "cat/final" {
					t.Error(moves)
				}
			} else if len(moves) != 2 || moves["cat/first-1"] != "cat/current" || moves["cat/other-1"] != "cat/nonquarter" {
				t.Error(moves)
			}
		})
	}
}

func TestPMSRejectInvalidUpdates(t *testing.T) {
	for _, line := range []string{"move cat/pkg:0 cat/new", "move cat/pkg =cat/bad-1", "move cat/pkg bad/../target", "slotmove cat/pkg 0 2/3", "slotmove cat/pkg +bad 2", "slotmove cat/pkg 1 0=", "slotmove cat/pkg-1 0 1", "slotmove cat/pkg[foo?] 0 1"} {
		repo := t.TempDir()
		writeUpdate(t, repo, "# comment\n"+line+"\n")
		if _, err := PendingMoves(nil, []Repository{{Name: "gentoo", Root: repo}}); err == nil || !strings.Contains(err.Error(), "1Q-2026:2") {
			t.Errorf("line %q: %v", line, err)
		}
	}
}

func BenchmarkCheckPackageRules(b *testing.B) {
	var commands []Command
	for i := range 540 {
		commands = append(commands, Command{Kind: "move", Package: fmt.Sprintf("cat/old%d", i), Destination: fmt.Sprintf("cat/new%d", i)})
	}
	pkg := vdb.Package{Category: "cat", Package: "consumer", Version: "2", Slot: "0", RDepend: "cat/lib || ( cat/old539 cat/other )", Depend: "cat/lib cat/other", BDepend: "dev-lang/go"}
	for b.Loop() {
		a, changed, err := checkPackage("/vdb", pkg, commands)
		if err != nil || !changed || a.Files["RDEPEND"] != "cat/lib || ( cat/new539 cat/other )\n" {
			b.Fatalf("%v %v", a, err)
		}
	}
}

func TestSavedRecipeCollision(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		base := t.TempDir()
		db, repo := filepath.Join(base, "db"), filepath.Join(base, "repo")
		writeUpdate(t, repo, "move cat/old new/pkg\n")
		writeInstalled(t, db, "cat/old-1", "0", "gentoo", map[string]string{"old-1.ebuild": "old"})
		if conflict {
			if err := os.WriteFile(filepath.Join(db, "cat/old-1/pkg-1.ebuild"), []byte("other"), 0644); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := os.Symlink("old-1.ebuild", filepath.Join(db, "cat/old-1/pkg-1.ebuild")); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Check(db, []Repository{{Name: "gentoo", Root: repo}}); err == nil {
			t.Error("would overwrite existing recipe")
		}
	}
}

func TestPMSTreeUpdates(t *testing.T) {
	for _, api := range []string{"0", "7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			root := t.TempDir()
			db, repo := filepath.Join(root, "var/db/pkg"), filepath.Join(root, "repo")
			updates := filepath.Join(repo, "profiles/updates")
			if err := os.MkdirAll(updates, 0755); err != nil {
				t.Fatal(err)
			}
			write := func(name, body string) {
				if err := os.WriteFile(filepath.Join(repo, "profiles", name), []byte(body+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if api != "0" {
				write("eapi", api)
			}
			write("changes", "move cat/old cat/lib\nslotmove >=cat/lib-2 0 1\nslotmove cat/lib 1 2")
			write("updates/.hidden", "invalid")
			write("updates/latest", "slotmove cat/lib 2 3")
			for file, target := range map[string]string{"4Q-2025": "../changes", "1Q-2026": "../missing", "2Q-2026": "../changes/child", "3Q-2026": ".."} {
				if err := os.Symlink(target, filepath.Join(updates, file)); err != nil {
					t.Fatal(err)
				}
			}
			if err := syscall.Mkfifo(filepath.Join(updates, "4Q-2026"), 0600); err != nil {
				t.Fatal(err)
			}
			for i, slot := range []string{"0", "0/abi", "4"} {
				writeInstalled(t, db, fmt.Sprintf("cat/old-%d", i+1), slot, "gentoo", nil)
			}
			repos := []Repository{{Name: "gentoo", Root: repo, Master: true}}
			report, err := Check(db, repos)
			if err != nil {
				t.Fatal(err)
			}
			if err := Apply(report.Actions, ApplyConfig{RootDir: root, VDBRoot: db, JournalDir: filepath.Join(root, "journal")}); err != nil {
				t.Fatal(err)
			}
			moved := "2/abi"
			if api == "8" || api == "9" {
				moved = "3/abi"
			}
			for i, want := range []string{"0", moved, "4"} {
				path := filepath.Join(db, fmt.Sprintf("cat/lib-%d/SLOT", i+1))
				data, err := os.ReadFile(path)
				if err != nil || strings.TrimSpace(string(data)) != want {
					t.Errorf("%s got %q, want %q (%v)", path, data, want, err)
				}
			}
			again, err := Check(db, repos)
			if err != nil || len(again.Actions) != 0 {
				t.Fatalf("repeat check %v %v", again, err)
			}
			// Changing an installed slot must not erase a world version constraint.
			world := filepath.Join(root, "world")
			if err := os.WriteFile(world, []byte(">=cat/old-2\n"), 0644); err != nil {
				t.Fatal(err)
			}
			plan, err := worldmaint.Check(world, db, repo, &portage.Config{})
			if err != nil {
				t.Fatal(err)
			}
			if got := worldmaint.Apply(plan.Entries, plan.Actions); len(got) != 1 || got[0] != ">=cat/lib-2" {
				t.Fatalf("world: %q", got)
			}
			write("eapi", "future")
			if _, err := Check(db, repos); err == nil || !strings.Contains(err.Error(), "unsupported") {
				t.Fatalf("unsupported EAPI: %v", err)
			}
		})
	}
}
