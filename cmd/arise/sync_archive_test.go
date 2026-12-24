package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

func TestArchiveSyncLayeredConfiguration(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "etc/portage")
	shipped := filepath.Join(root, "usr/share/portage/config")
	for _, dir := range []string{cfg, shipped} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GENTOO_MIRRORS", "https://example.invalid/mirror")
	for p, data := range map[string]string{
		filepath.Join(shipped, "repos.conf"): "[gentoo]\nlocation = /repos/gentoo\nsync-type = rsync\nsync-uri = rsync://example.invalid/gentoo\nsync-openpgp-key-path = /keys/gentoo.asc\nsync-webrsync-verify-signature = yes\n",
		filepath.Join(cfg, "repos.conf"):     "[gentoo]\nsync-type = webrsync\nsync-webrsync-keep-snapshots = true\n[demo]\nlocation = /repos/demo\nsync-type = zipfile\nsync-uri = https://example.invalid/demo.zip\nsync-archive-verify-signature = yes\nsync-openpgp-key-path = /keys/demo.asc\nsync-archive-signature-uri = https://example.invalid/demo.sig\n",
	} {
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := portage.ReadEffectiveReposConf(cfg)
	if err != nil {
		t.Fatal(err)
	}
	targets := configuredSyncTargets("/repos/gentoo", "", entries)
	if err := configureArchiveSync(targets, cfg); err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || targets[0].URL != "https://example.invalid/mirror" || !targets[0].Archive.KeepSnapshots || targets[0].Archive.KeyPath != "/keys/gentoo.asc" || targets[1].Archive.KeyPath != "/keys/demo.asc" || targets[1].Archive.SignatureURI != "https://example.invalid/demo.sig" {
		t.Fatalf("misrouted sync configuration: %+v", targets)
	}
}

func TestArchiveSyncFailsClosedOnBadConfig(t *testing.T) {
	for _, tc := range []struct{ kind, key, value, want string }{
		{"zipfile", "sync-archive-verify-signature", "yes", "sync-openpgp-key-path"},
		{"zipfile", "sync-archive-verify-signature", "typo", "yes or no"},
		{"tarball", "sync-archive-signature-uri", "https://example.invalid/file.sig", "sync-openpgp-key-path"},
		{"tarball", "sync-archive-verfy-signature", "true", "unknown archive option"},
		{"tarball", "sync-openpgp-key-path", "relative", "absolute"},
		{"webrsync", "sync-webrsync-verify-signature", "no", "signed snapshots"},
		{"webrsync", "sync-webrsync-delta", "true", "delta snapshots"},
	} {
		targets := []repositorySyncTarget{{Name: "gentoo", URL: "https://example.invalid", SyncType: tc.kind, SyncOptions: map[string]string{tc.key: tc.value}}}
		if err := configureArchiveSync(targets, t.TempDir()); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}
