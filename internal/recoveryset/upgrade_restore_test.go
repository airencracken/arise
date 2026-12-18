package recoveryset

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/merge"
)

func TestRestoreReplacesUpgradedSlotAndIsRepeatable(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	old := createInstalledFixture(t, root, root, "app-misc", "demo", "1", "usr/bin/demo")
	parallel := createInstalledFixture(t, root, root, "app-misc", "demo", "3", "usr/bin/demo-slot1")
	if err := os.WriteFile(filepath.Join(parallel, "SLOT"), []byte("1/3"), 0644); err != nil {
		t.Fatal(err)
	}
	publish := validRequest(base, root, []Package{{VDBEntryPath: old}})
	setPath, err := Publish(context.Background(), publish)
	if err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(base, "image")
	if err := os.MkdirAll(filepath.Join(image, "usr/bin"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"demo", "demo-new-only"} {
		if err := os.WriteFile(filepath.Join(image, "usr/bin", name), []byte("upgraded"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	vdb := filepath.Join(root, "vdb")
	journals := filepath.Join(base, "journals")
	if err := merge.Merge(context.Background(), image, merge.MergeConfig{
		RootDir: root, VdbDir: vdb, JournalDir: journals,
		Category: "app-misc", Package: "demo", Version: "2",
		ReplacedVDBPath: old, VDBMetadata: map[string]string{"SLOT": "0/2", "EAPI": "8"},
	}); err != nil {
		t.Fatal(err)
	}
	request := RestoreRequest{
		SetPath: setPath, RootDir: root, VDBDir: vdb, JournalDir: journals,
		CurrentConfiguration: publish.ConfigurationFingerprint,
		CurrentRepository:    publish.RepositoryFingerprint,
	}
	injected := errors.New("interrupted before restore commit")
	request.Merge = func(ctx context.Context, image string, cfg merge.MergeConfig) error {
		cfg.AfterPayloadSync = func() error { return injected }
		return merge.Merge(ctx, image, cfg)
	}
	if err := Restore(context.Background(), request); !errors.Is(err, injected) {
		t.Fatalf("interrupted restore: %v", err)
	}
	if content, err := os.ReadFile(filepath.Join(root, "usr/bin/demo")); err != nil || string(content) != "upgraded" {
		t.Fatalf("interrupted restore did not roll back: %q, %v", content, err)
	}
	if _, err := os.Stat(filepath.Join(vdb, "app-misc/demo-2/CONTENTS")); err != nil {
		t.Fatalf("interrupted restore lost upgraded VDB: %v", err)
	}
	request.Merge = nil
	for attempt := 0; attempt < 2; attempt++ {
		if err := Restore(context.Background(), request); err != nil {
			t.Fatalf("restore attempt %d: %v", attempt+1, err)
		}
		for _, path := range []string{old, parallel, filepath.Join(root, "usr/bin/demo-slot1")} {
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("restore lost %s: %v", path, err)
			}
		}
		for _, path := range []string{filepath.Join(vdb, "app-misc/demo-2"), filepath.Join(root, "usr/bin/demo-new-only")} {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("restore retained upgrade state %s: %v", path, err)
			}
		}
		if content, err := os.ReadFile(filepath.Join(root, "usr/bin/demo")); err != nil || string(content) != "app-misc/demo" {
			t.Fatalf("restored payload = %q, %v", content, err)
		}
	}
}

func TestCanceledRestorePreservesSetStatusAndFilesystem(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "source")
	old := createInstalledFixture(t, base, root, "app-misc", "demo", "1", "usr/bin/demo")
	publish := validRequest(base, root, []Package{{VDBEntryPath: old}})
	setPath, err := Publish(context.Background(), publish)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request := RestoreRequest{
		SetPath: setPath, RootDir: filepath.Join(base, "target"), VDBDir: filepath.Join(base, "target/vdb"),
		JournalDir: filepath.Join(base, "journals"), WorkDir: filepath.Join(base, "work"),
		CurrentConfiguration: publish.ConfigurationFingerprint, CurrentRepository: publish.RepositoryFingerprint,
	}
	if err := Restore(ctx, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled restore: %v", err)
	}
	status, err := ReadStatus(setPath)
	if err != nil || status.Status != StatusActive {
		t.Fatalf("canceled restore changed set status: %+v, %v", status, err)
	}
	for _, path := range []string{request.RootDir, request.WorkDir, request.JournalDir} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("canceled restore created %s: %v", path, err)
		}
	}
}

func TestRestoreReplacementRejectsAmbiguousOrUnreadableSlot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	first := createInstalledFixture(t, base, root, "app-misc", "demo", "1", "usr/bin/demo")
	second := createInstalledFixture(t, base, root, "app-misc", "demo", "2", "usr/bin/demo")
	vdb := filepath.Join(base, "vdb")
	if _, err := restoreReplacement(vdb, "app-misc", "demo", "0/old", first); err == nil {
		t.Fatal("ambiguous installed slot accepted")
	}
	if err := os.Remove(filepath.Join(second, "SLOT")); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreReplacement(vdb, "app-misc", "demo", "0", first); err == nil {
		t.Fatal("unreadable installed slot accepted")
	}
}
func TestRestorePreservesLocalConfigAcrossRetries(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, root, root, "app-misc", "demo", "1", "etc/demo.conf")
	p := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	set, err := Publish(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(root, "etc/demo.conf")
	if err := os.WriteFile(local, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	r := RestoreRequest{SetPath: set, RootDir: root, VDBDir: filepath.Join(root, "vdb"), JournalDir: filepath.Join(base, "journals"), CurrentConfiguration: p.ConfigurationFingerprint, CurrentRepository: p.RepositoryFingerprint}
	for i := 0; i < 2; i++ {
		if err := Restore(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(local); err != nil || string(b) != "local" {
			t.Fatalf("restore %d overwrote local edits: %q %v", i, b, err)
		}
		pending, _ := filepath.Glob(filepath.Join(root, "etc/._cfg*_demo.conf"))
		if len(pending) != 1 || filepath.Base(pending[0]) != "._cfg0000_demo.conf" {
			t.Fatalf("restore %d pending files: %v", i, pending)
		}
		if b, err := os.ReadFile(pending[0]); err != nil || string(b) != "app-misc/demo" {
			t.Fatalf("missing archived version: %q %v", b, err)
		}
	}
}

func TestRestoreDoesNotPromoteLocalEditsToPackageDefaults(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, root, root, "app-misc", "demo", "1", "etc/demo.conf")
	local := filepath.Join(root, "etc/demo.conf")
	contents := filepath.Join(vdb, "CONTENTS")
	original := "dir /etc\nobj /etc/demo.conf d41d8cd98f00b204e9800998ecf8427e 1700000000\n"
	if err := os.WriteFile(contents, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	p := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	capture := func(id, text string) string {
		t.Helper()
		if err := os.WriteFile(local, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
		p.SetID = id
		set, err := Publish(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		return set
	}
	factory := capture("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "")
	edited := capture("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "local edit")
	r := RestoreRequest{SetPath: edited, RootDir: root, VDBDir: filepath.Join(root, "vdb"), JournalDir: filepath.Join(base, "journals"), CurrentConfiguration: p.ConfigurationFingerprint, CurrentRepository: p.RepositoryFingerprint}
	if err := Restore(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(contents); err != nil || string(b) != original {
		t.Errorf("lost original package digest: %q %v", b, err)
	}
	r.SetPath = factory
	if err := Restore(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(local); err != nil || string(b) != "local edit" {
		t.Fatalf("second restore overwrote local edits: %q %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "etc/._cfg0000_demo.conf")); err != nil || len(b) != 0 {
		t.Fatalf("missing pending factory default: %q %v", b, err)
	}
}

func TestRestorePreservesCapturedVDBBytes(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, root, root, "app-misc", "demo", "1", "usr/lib/demo.o")
	// A 32-bit i386 relocatable object with no dynamic section.
	object := make([]byte, 52)
	copy(object, "\x7fELF\x01\x01\x01")
	object[16], object[18], object[20], object[40] = 1, 3, 1, 52
	if err := os.WriteFile(filepath.Join(root, "usr/lib/demo.o"), object, 0644); err != nil {
		t.Fatal(err)
	}
	// bzip2 -1 of "export ARCH=amd64\n". Recompression changes the bytes.
	env, err := base64.StdEncoding.DecodeString("QlpoMTFBWSZTWYbS93YAAAXfgAAQQAAFAihAEAAmAtRAIAAxTTIxMTEKNDQ9I02iRhuKAB5u/MEyLuSKcKEhDaXu7A==")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"NEEDED":          "/usr/lib/demo.o \n",
		"NEEDED.ELF.2":    "386;/usr/lib/demo.o;;;;x86_32\n",
		"environment.bz2": string(env),
		"COUNTER":         "5219",
		"DEBUGBUILD":      "",
		"SLOT":            "0\n",
	}
	for name, data := range want {
		if err := os.WriteFile(filepath.Join(vdb, name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	p := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	set, err := Publish(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(base, "restore")
	r := RestoreRequest{SetPath: set, RootDir: dest, VDBDir: filepath.Join(dest, "vdb"), JournalDir: filepath.Join(base, "journals"), CurrentConfiguration: p.ConfigurationFingerprint, CurrentRepository: p.RepositoryFingerprint}
	if err := Restore(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	for name, data := range want {
		got, err := os.ReadFile(filepath.Join(r.VDBDir, "app-misc/demo-1", name))
		if err != nil || string(got) != data {
			t.Errorf("restored %s = %q, want %q, error %v", name, got, data, err)
		}
	}
}

func TestRestoreSplitUsrServiceDirectory(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, root, root, "app-misc", "demo", "1", "usr/lib/systemd/system/demo.service")
	// systemd-utils owns the link. An older provider still records a directory.
	if err := os.WriteFile(filepath.Join(vdb, "CONTENTS"), []byte("dir /lib/systemd\ndir /lib/systemd/system\nobj /lib/systemd/system/demo.service digest 1700000000\n"), 0644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(base, "restore")
	for _, dir := range []string{root, dest} {
		if err := os.MkdirAll(filepath.Join(dir, "lib"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../usr/lib/systemd", filepath.Join(dir, "lib/systemd")); err != nil {
			t.Fatal(err)
		}
	}
	p := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	set, err := Publish(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	r := RestoreRequest{SetPath: set, RootDir: dest, VDBDir: filepath.Join(dest, "vdb"), JournalDir: filepath.Join(base, "journals"), CurrentConfiguration: p.ConfigurationFingerprint, CurrentRepository: p.RepositoryFingerprint}
	if err := Restore(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(dest, "lib/systemd")); err != nil || target != "../usr/lib/systemd" {
		t.Fatalf("directory alias changed: %q, %v", target, err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "lib/systemd/system/demo.service")); err != nil || string(data) != "app-misc/demo" {
		t.Fatalf("service payload: %q, %v", data, err)
	}
	data, err := os.ReadFile(filepath.Join(r.VDBDir, "app-misc/demo-1/CONTENTS"))
	if err != nil || !strings.Contains(string(data), "obj /usr/lib/systemd/system/demo.service ") || strings.Contains(string(data), "sym /lib/systemd ") {
		t.Fatalf("ownership after restore: %q, %v", data, err)
	}
}
