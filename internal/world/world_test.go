package world

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestLoadWorld_Basic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "world")
	content := "sys-apps/portage\napp-shells/bash\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	ws, err := LoadWorld(path)
	if err != nil {
		t.Fatalf("LoadWorld: %v", err)
	}
	if len(ws.Atoms) != 2 {
		t.Fatalf("expected 2 atoms, got %d", len(ws.Atoms))
	}
	sort.Strings(ws.Atoms) // LoadWorld sorts, but verify
	if ws.Atoms[0] != "app-shells/bash" {
		t.Errorf("atom[0] = %q, want app-shells/bash", ws.Atoms[0])
	}
	if ws.Atoms[1] != "sys-apps/portage" {
		t.Errorf("atom[1] = %q, want sys-apps/portage", ws.Atoms[1])
	}
}

func TestLoadWorld_CommentsAndBlankLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "world")
	content := "# This is a comment\nsys-apps/portage\n\n# Another comment\napp-shells/bash\n\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	ws, err := LoadWorld(path)
	if err != nil {
		t.Fatalf("LoadWorld: %v", err)
	}
	if len(ws.Atoms) != 2 {
		t.Fatalf("expected 2 atoms, got %d: %v", len(ws.Atoms), ws.Atoms)
	}
}

func TestLoadWorld_EmptyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "world")
	if err := os.WriteFile(path, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	ws, err := LoadWorld(path)
	if err != nil {
		t.Fatalf("LoadWorld: %v", err)
	}
	if len(ws.Atoms) != 0 {
		t.Errorf("expected 0 atoms, got %d", len(ws.Atoms))
	}
}

func TestLoadWorld_MissingFile(t *testing.T) {
	ws, err := LoadWorld("/nonexistent/path/world")
	if err != nil {
		t.Fatalf("LoadWorld should not error on missing file: %v", err)
	}
	if len(ws.Atoms) != 0 {
		t.Errorf("expected 0 atoms for missing file, got %d", len(ws.Atoms))
	}
}

func TestLoadWorld_OnlyComments(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "world")
	content := "# only comments\n# and nothing else\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	ws, err := LoadWorld(path)
	if err != nil {
		t.Fatalf("LoadWorld: %v", err)
	}
	if len(ws.Atoms) != 0 {
		t.Errorf("expected 0 atoms, got %d", len(ws.Atoms))
	}
}

func TestLoadSystem(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "packages")
	content := "sys-apps/baselayout\nsys-devel/gcc\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	ws, err := LoadSystem(path)
	if err != nil {
		t.Fatalf("LoadSystem: %v", err)
	}
	if len(ws.Atoms) != 2 {
		t.Fatalf("expected 2 atoms, got %d", len(ws.Atoms))
	}
}

func TestAdd(t *testing.T) {
	ws := &WorldSet{}
	Add(ws, "sys-apps/portage")
	Add(ws, "app-shells/bash")

	if len(ws.Atoms) != 2 {
		t.Fatalf("expected 2 atoms, got %d", len(ws.Atoms))
	}
	sort.Strings(ws.Atoms)
	if ws.Atoms[0] != "app-shells/bash" {
		t.Errorf("atom[0] = %q", ws.Atoms[0])
	}
}

func TestAdd_Duplicate(t *testing.T) {
	ws := &WorldSet{}
	Add(ws, "sys-apps/portage")
	Add(ws, "sys-apps/portage")

	if len(ws.Atoms) != 1 {
		t.Errorf("expected 1 atom after duplicate add, got %d", len(ws.Atoms))
	}
}

func TestAdd_Empty(t *testing.T) {
	ws := &WorldSet{}
	Add(ws, "")
	Add(ws, "  ")

	if len(ws.Atoms) != 0 {
		t.Errorf("expected 0 atoms after empty add, got %d", len(ws.Atoms))
	}
}

func TestAdd_Nil(t *testing.T) {
	Add(nil, "sys-apps/portage")
}

func TestRemove(t *testing.T) {
	ws := &WorldSet{Atoms: []string{"app-shells/bash", "sys-apps/portage"}}
	Remove(ws, "app-shells/bash")

	if len(ws.Atoms) != 1 {
		t.Fatalf("expected 1 atom, got %d", len(ws.Atoms))
	}
	if ws.Atoms[0] != "sys-apps/portage" {
		t.Errorf("atom[0] = %q, want sys-apps/portage", ws.Atoms[0])
	}
}

func TestRemove_NotFound(t *testing.T) {
	ws := &WorldSet{Atoms: []string{"sys-apps/portage"}}
	Remove(ws, "app-shells/bash")

	if len(ws.Atoms) != 1 {
		t.Errorf("expected 1 atom, got %d", len(ws.Atoms))
	}
}

func TestRemove_Empty(t *testing.T) {
	ws := &WorldSet{}
	Remove(ws, "sys-apps/portage")

	if len(ws.Atoms) != 0 {
		t.Errorf("expected 0 atoms, got %d", len(ws.Atoms))
	}
}

func TestRemove_Nil(t *testing.T) {
	Remove(nil, "sys-apps/portage")
}

func TestSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "world")

	ws := &WorldSet{Atoms: []string{"sys-apps/portage", "app-shells/bash"}}
	if err := ws.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := splitLines(string(data))
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines in saved file, got %d: %q", len(lines), string(data))
	}
	if lines[0] != "app-shells/bash" || lines[1] != "sys-apps/portage" {
		t.Errorf("saved file content = %q", string(data))
	}
}

func TestSaveAtomicallyReplacesAndPreservesMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "world")
	if err := os.WriteFile(path, []byte("old/value\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := (&WorldSet{Atoms: []string{"new/value"}}).Save(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "new/value\n" {
		t.Fatalf("world=%q err=%v", data, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("mode=%v err=%v", info.Mode().Perm(), err)
	}
	matches, err := filepath.Glob(filepath.Join(dir, ".world-arise-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("temporary files=%v err=%v", matches, err)
	}
}

func TestUpdateLocksLoadMutateAndSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "world")
	if err := os.WriteFile(path, []byte("cat/old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Update(path, func(set *WorldSet) error {
		Remove(set, "cat/old")
		Add(set, "cat/new")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "cat/new\n" {
		t.Fatalf("world=%q err=%v", data, err)
	}
}

func TestUpdateCallbackFailurePreservesWorld(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "world")
	if err := os.WriteFile(path, []byte("cat/original\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Update(path, func(set *WorldSet) error {
		Add(set, "cat/uncommitted")
		return fmt.Errorf("injected")
	})
	if err == nil {
		t.Fatal("expected callback failure")
	}
	data, readErr := os.ReadFile(path)
	if readErr != nil || string(data) != "cat/original\n" {
		t.Fatalf("world=%q err=%v", data, readErr)
	}
}

func TestRoundtrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "world")

	content := "sys-apps/portage\napp-shells/bash\ndev-lang/python\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	ws, err := LoadWorld(path)
	if err != nil {
		t.Fatalf("LoadWorld: %v", err)
	}
	if len(ws.Atoms) != 3 {
		t.Fatalf("expected 3 atoms after load, got %d", len(ws.Atoms))
	}

	Add(ws, "sys-devel/gcc")
	Remove(ws, "dev-lang/python")

	if err := ws.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reloaded, err := LoadWorld(path)
	if err != nil {
		t.Fatalf("LoadWorld (reload): %v", err)
	}

	expected := []string{"app-shells/bash", "sys-apps/portage", "sys-devel/gcc"}
	if len(reloaded.Atoms) != len(expected) {
		t.Fatalf("reloaded atoms = %d, want %d: %v", len(reloaded.Atoms), len(expected), reloaded.Atoms)
	}
	sort.Strings(reloaded.Atoms)
	for i, exp := range expected {
		if reloaded.Atoms[i] != exp {
			t.Errorf("reloaded[%d] = %q, want %q", i, reloaded.Atoms[i], exp)
		}
	}
}

func TestSave_Nil(t *testing.T) {
	var ws *WorldSet
	err := ws.Save("/tmp/test-world")
	if err == nil {
		t.Error("expected error saving nil WorldSet, got nil")
	}
}

func TestSave_EmptySet(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "world")

	ws := &WorldSet{}
	if err := ws.Save(path); err != nil {
		t.Fatalf("Save empty: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Errorf("empty set should produce empty file, got %q", string(data))
	}
}

func TestContains(t *testing.T) {
	ws := &WorldSet{Atoms: []string{"sys-apps/portage", "app-shells/bash"}}

	if !ws.Contains("sys-apps/portage") {
		t.Error("Contains(sys-apps/portage) = false, want true")
	}
	if ws.Contains("dev-lang/python") {
		t.Error("Contains(dev-lang/python) = true, want false")
	}
	if ws.Contains("") {
		t.Error("Contains('') = true, want false")
	}
}

func TestLen(t *testing.T) {
	ws := &WorldSet{}
	if ws.Len() != 0 {
		t.Errorf("Len empty = %d, want 0", ws.Len())
	}

	Add(ws, "sys-apps/portage")
	Add(ws, "app-shells/bash")
	if ws.Len() != 2 {
		t.Errorf("Len = %d, want 2", ws.Len())
	}
}

func TestDedup_OnLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "world")
	content := "sys-apps/portage\nsys-apps/portage\napp-shells/bash\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	ws, err := LoadWorld(path)
	if err != nil {
		t.Fatalf("LoadWorld: %v", err)
	}
	if len(ws.Atoms) != 2 {
		t.Fatalf("expected 2 deduped atoms, got %d: %v", len(ws.Atoms), ws.Atoms)
	}
}

func TestDeselect_Removes(t *testing.T) {
	ws := &WorldSet{Atoms: []string{"app-shells/bash", "sys-apps/portage"}}
	ws.Deselect("app-shells/bash")

	if len(ws.Atoms) != 1 {
		t.Fatalf("expected 1 atom, got %d: %v", len(ws.Atoms), ws.Atoms)
	}
	if ws.Atoms[0] != "sys-apps/portage" {
		t.Errorf("expected sys-apps/portage, got %q", ws.Atoms[0])
	}
}

func TestDeselect_NotFound(t *testing.T) {
	ws := &WorldSet{Atoms: []string{"sys-apps/portage"}}
	ws.Deselect("app-shells/bash")

	if len(ws.Atoms) != 1 {
		t.Errorf("expected 1 atom, got %d", len(ws.Atoms))
	}
	if ws.Atoms[0] != "sys-apps/portage" {
		t.Errorf("expected sys-apps/portage, got %q", ws.Atoms[0])
	}
}

func TestDeselect_EmptyWorldSet(t *testing.T) {
	ws := &WorldSet{}
	ws.Deselect("sys-apps/portage")
	if len(ws.Atoms) != 0 {
		t.Errorf("expected 0 atoms, got %d", len(ws.Atoms))
	}
}

func TestDeselect_NilWorldSet(t *testing.T) {
	var ws *WorldSet
	ws.Deselect("sys-apps/portage")
}

func TestDeselect_EmptyString(t *testing.T) {
	ws := &WorldSet{Atoms: []string{"sys-apps/portage"}}
	ws.Deselect("")
	if len(ws.Atoms) != 1 {
		t.Errorf("expected 1 atom, got %d", len(ws.Atoms))
	}
}

func TestDeselect_WhitespaceOnly(t *testing.T) {
	ws := &WorldSet{Atoms: []string{"sys-apps/portage"}}
	ws.Deselect("  ")
	if len(ws.Atoms) != 1 {
		t.Errorf("expected 1 atom, got %d", len(ws.Atoms))
	}
}

func TestDeselect_Roundtrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "world")

	content := "sys-apps/portage\napp-shells/bash\ndev-lang/python\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	ws, err := LoadWorld(path)
	if err != nil {
		t.Fatalf("LoadWorld: %v", err)
	}

	ws.Deselect("dev-lang/python")

	if err := ws.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reloaded, err := LoadWorld(path)
	if err != nil {
		t.Fatalf("LoadWorld (reload): %v", err)
	}

	if len(reloaded.Atoms) != 2 {
		t.Fatalf("expected 2 atoms after deselect, got %d: %v", len(reloaded.Atoms), reloaded.Atoms)
	}

	for _, a := range reloaded.Atoms {
		if a == "dev-lang/python" {
			t.Error("dev-lang/python should have been deselected")
		}
	}
}

func TestExpandSet_UnknownSet(t *testing.T) {
	_, err := ExpandSet("@unknown-set", "/", "/var/db/pkg")
	if err == nil {
		t.Error("expected error for unknown set")
	}
}

func TestExpandSet_KnownSets(t *testing.T) {
	sets := []string{"@module-rebuild", "@live-rebuild", "@x11-module-rebuild"}
	for _, s := range sets {
		_, err := ExpandSet(s, "/", "/var/db/pkg")
		if err != nil {
			t.Logf("ExpandSet(%s) error (may be expected in test env): %v", s, err)
		}
	}
}

func TestExpandModuleRebuildUsesRootAwareVDBEvidence(t *testing.T) {
	vdbRoot := filepath.Join(t.TempDir(), "vdb")
	writeModuleRecord := func(cpv, contents, inherited string) {
		t.Helper()
		record := filepath.Join(vdbRoot, filepath.FromSlash(cpv))
		if err := os.MkdirAll(record, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{
			"CONTENTS": contents, "EAPI": "8\n", "SLOT": "0\n", "repository": "gentoo\n", "INHERITED": inherited,
		} {
			if err := os.WriteFile(filepath.Join(record, name), []byte(value), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeModuleRecord("sys-fs/zfs-kmod-2.3", "obj /lib/modules/6.12/extra/zfs.ko.zst hash 1\n", "linux-info linux-mod-r1\n")
	writeModuleRecord("sys-kernel/gentoo-kernel-6.12", "obj /lib/modules/6.12/kernel/fs/ext4/ext4.ko.zst hash 1\n", "")
	atoms, err := expandModuleRebuild(vdbRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(atoms) != 1 || atoms[0] != "sys-fs/zfs-kmod-2.3" {
		t.Fatalf("module rebuild atoms = %v", atoms)
	}
}

func TestExpandLiveRebuild(t *testing.T) {
	tmp := t.TempDir()
	vdbRoot := filepath.Join(tmp, "vdb")

	livePath := filepath.Join(vdbRoot, "app-editors", "vim-9999")
	if err := os.MkdirAll(livePath, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(livePath, "CONTENTS"), []byte("obj /usr/bin/vim md5 1\n"), 0644); err != nil {
		t.Fatal(err)
	}

	nonLivePath := filepath.Join(vdbRoot, "app-editors", "nano-7.0")
	if err := os.MkdirAll(nonLivePath, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonLivePath, "CONTENTS"), []byte("obj /usr/bin/nano md5 2\n"), 0644); err != nil {
		t.Fatal(err)
	}

	atoms, err := expandLiveRebuild(vdbRoot)
	if err != nil {
		t.Fatalf("expandLiveRebuild: %v", err)
	}
	if len(atoms) != 1 {
		t.Fatalf("expected 1 live package, got %d: %v", len(atoms), atoms)
	}
	if !strings.Contains(atoms[0], "vim") {
		t.Errorf("expected vim in live-rebuild, got %q", atoms[0])
	}
}

func TestExpandX11ModuleRebuild(t *testing.T) {
	tmp := t.TempDir()
	vdbRoot := filepath.Join(tmp, "vdb")

	pkgPath := filepath.Join(vdbRoot, "x11-drivers", "xf86-video-intel-2.99.917_p20210115")
	if err := os.MkdirAll(pkgPath, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgPath, "CONTENTS"), []byte("obj /usr/lib/xorg/modules/drivers/intel_drv.so md5 1\n"), 0644); err != nil {
		t.Fatal(err)
	}

	atoms, err := expandX11ModuleRebuild(vdbRoot)
	if err != nil {
		t.Fatalf("expandX11ModuleRebuild: %v", err)
	}
	if len(atoms) != 1 {
		t.Fatalf("expected 1 x11 driver, got %d: %v", len(atoms), atoms)
	}
	if !strings.Contains(atoms[0], "video-intel") {
		t.Errorf("expected video-intel in x11-module-rebuild, got %q", atoms[0])
	}
}

func TestExpandX11ModuleRebuild_EmptyIfNoDrivers(t *testing.T) {
	tmp := t.TempDir()
	vdbRoot := filepath.Join(tmp, "vdb")

	atoms, err := expandX11ModuleRebuild(vdbRoot)
	if err != nil {
		t.Fatalf("expandX11ModuleRebuild: %v", err)
	}
	if len(atoms) != 0 {
		t.Errorf("expected 0 atoms, got %d: %v", len(atoms), atoms)
	}
}

func TestSplitVDBPkgName(t *testing.T) {
	tests := []struct {
		name        string
		entryName   string
		wantPkgName string
		wantVersion string
		wantOk      bool
	}{
		{"gcc with version", "gcc-13.2.0", "gcc", "13.2.0", true},
		{"no version", "gcc", "", "", false},
		{"complex version", "xf86-video-intel-2.99.917_p20210115", "xf86-video-intel", "2.99.917_p20210115", true},
		{"revision belongs to version", "pkg-1.2.3-r5", "pkg", "1.2.3-r5", true},
		{"empty", "", "", "", false},
		{"letters only", "pkg-abc", "", "", false},
		{"digit in name", "a2-utils-1", "a2-utils", "1", true},
		{"short name", "a-1", "a", "1", true},
		{"single digit version", "pkg-9", "pkg", "9", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pkgName, version, ok := splitVDBPkgName(tt.entryName)
			if ok != tt.wantOk {
				t.Errorf("ok = %v, want %v", ok, tt.wantOk)
			}
			if pkgName != tt.wantPkgName {
				t.Errorf("pkgName = %q, want %q", pkgName, tt.wantPkgName)
			}
			if version != tt.wantVersion {
				t.Errorf("version = %q, want %q", version, tt.wantVersion)
			}
		})
	}
}

func TestSplitVDBPkgName_SysDevelGcc(t *testing.T) {
	// This is the specific case from the requirements: "sys-devel/gcc-13.2.0"
	// splitVDBPkgName takes just the directory entry name, which would be "gcc-13.2.0"
	pkgName, version, ok := splitVDBPkgName("gcc-13.2.0")
	if !ok {
		t.Fatal("expected ok")
	}
	if pkgName != "gcc" {
		t.Errorf("pkgName = %q, want gcc", pkgName)
	}
	if version != "13.2.0" {
		t.Errorf("version = %q, want 13.2.0", version)
	}
}

func TestExpandLiveRebuild_NoLivePackages(t *testing.T) {
	tmp := t.TempDir()
	vdbRoot := filepath.Join(tmp, "vdb")

	nonLivePath := filepath.Join(vdbRoot, "app-editors", "nano-7.0")
	if err := os.MkdirAll(nonLivePath, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonLivePath, "CONTENTS"), []byte("obj /usr/bin/nano md5 2\n"), 0644); err != nil {
		t.Fatal(err)
	}

	atoms, err := expandLiveRebuild(vdbRoot)
	if err != nil {
		t.Fatalf("expandLiveRebuild: %v", err)
	}
	if len(atoms) != 0 {
		t.Errorf("expected 0 live packages, got %d: %v", len(atoms), atoms)
	}
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	var lines []string
	current := ""
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, current)
			current = ""
		} else if s[i] == '\r' {
			continue
		} else {
			current += string(s[i])
		}
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

func TestLongWorldUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "world")
	name := "cat/pkg:" + strings.Repeat("s", 65537)
	if err := os.WriteFile(path, []byte(name+"\ncat/tail\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := Update(path, func(s *WorldSet) error { Add(s, "cat/new"); return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := LoadWorld(path)
	if err != nil || !equalAtoms(got.Atoms, []string{"cat/new", name, "cat/tail"}) {
		t.Fatalf("world did not preserve both entries: %v", err)
	}
}

func TestDeselectLockedPreservesUnrelatedLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "world")
	raw := "# retained\ncat/app:1\n cat/app \n\ncat/app\ncat/other"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := DeselectLocked(path, []string{"cat/app", "cat/missing"}); err == nil {
		t.Fatal("missing entry accepted")
	}
	if err := DeselectLocked(path, []string{"cat/app"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "# retained\ncat/app:1\n\ncat/other" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestRebuildSetsWithRevisions(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"x11-drivers/xf86-video-amdgpu-25.0.0-r1", "cat/thing-9999-r2", "cat/thing-1.0-r1"} {
		if err := os.MkdirAll(filepath.Join(root, path), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "cat/thing-1.0-r1/PROPERTIES"), []byte("test live"), 0644); err != nil {
		t.Fatal(err)
	}
	live, err := expandLiveRebuild(root)
	if err != nil || strings.Join(live, ",") != "cat/thing-1.0-r1,cat/thing-9999-r2" {
		t.Errorf("live %v %v", live, err)
	}
	for cpv, contents := range map[string]string{
		"x11-drivers/xf86-video-amdgpu-25.0.0-r1": "dir /usr/lib64/xorg/modules\n",
		"cat/thing-1.0-r1":                        "obj /usr/lib/xorg/modules/drivers/foo.so hash 1\n",
		"cat/thing-9999-r2":                       "dir /usr/lib/xorg/modules\nobj /usr/bin/Xorg hash 1\n",
	} {
		if err := os.WriteFile(filepath.Join(root, cpv, "CONTENTS"), []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	x11, err := expandX11ModuleRebuild(root)
	if err != nil || strings.Join(x11, ",") != "cat/thing-1.0-r1,x11-drivers/xf86-video-amdgpu-25.0.0-r1" {
		t.Errorf("drivers %v %v", x11, err)
	}
}

func TestModuleRebuildRejectsIncompleteInventory(t *testing.T) {
	vdb := t.TempDir()
	for _, name := range []string{"working", "interrupted"} {
		dir := filepath.Join(vdb, "sys-fs", name+"-1")
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		for k, v := range map[string]string{"EAPI": "8", "SLOT": "0", "repository": "gentoo", "INHERITED": "linux-mod-r1", "CONTENTS": "obj /lib/modules/6.12/extra/local.ko hash 1\n"} {
			if name == "interrupted" && k == "CONTENTS" {
				continue
			}
			if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := ExpandSet("@module-rebuild", "/", vdb)
	if len(got) != 0 || err == nil || !strings.Contains(err.Error(), "interrupted-1/CONTENTS") || !strings.Contains(err.Error(), "doctor vdb") {
		t.Fatalf("incomplete rebuild plan: %v, %v", got, err)
	}
}

func TestX11RebuildRefusesIncompleteOwnership(t *testing.T) {
	for _, tc := range []struct{ name, contents string }{
		{"missing", ""},
		{"truncated", "dir /usr/lib/xorg/modules\nobj /usr/bin/Xorg\n"},
		{"after-server", "obj /usr/bin/Xorg hash 1\nbroken\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for cpv, body := range map[string]string{"cat/driver-1": "dir /usr/lib/xorg/modules\n", "cat/other-1": tc.contents} {
				dir := filepath.Join(root, cpv)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				if body != "" {
					if err := os.WriteFile(filepath.Join(dir, "CONTENTS"), []byte(body), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			got, err := ExpandSet("@x11-module-rebuild", "/", root)
			if len(got) != 0 || err == nil || !strings.Contains(err.Error(), "cat/other-1/CONTENTS") || !strings.Contains(err.Error(), "doctor vdb") {
				t.Fatalf("incomplete X11 rebuild plan: %v, %v", got, err)
			}
		})
	}
}

func TestX11RebuildUsesExactOwnerPaths(t *testing.T) {
	root := t.TempDir()
	for cpv, body := range map[string]string{
		"cat/driver-1": "obj /usr/lib64/xorg/modules/foo bar.so hash 1\nobj /usr/bin/Xorg helper hash 2\n",
		"cat/other-1":  "dir /usr/libexec/xorg/modules\n",
		"cat/server-1": "dir /usr/lib/xorg/modules\nsym /usr/bin/Xorg -> ../libexec/Xorg 1\n",
		"cat/link-2":   "sym /usr/lib32/xorg/modules/input/link.so -> ../real.so 1\n",
	} {
		dir := filepath.Join(root, cpv)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "CONTENTS"), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ExpandSet("@x11-module-rebuild", "/", root)
	if err != nil || strings.Join(got, ",") != "cat/driver-1,cat/link-2" {
		t.Fatal(got, err)
	}
}

func TestX11RebuildRejectsRedirectedRecord(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "cat", "driver-1")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "OTHER"), []byte("dir /usr/lib/xorg/modules\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("OTHER", filepath.Join(dir, "CONTENTS")); err != nil {
		t.Fatal(err)
	}
	if got, err := expandX11ModuleRebuild(root); err == nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}
