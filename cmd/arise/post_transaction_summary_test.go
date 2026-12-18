package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

func TestPrintSavedPackageMessagesSummary(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "var", "log", "portage", "elog", "summary.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("LOG: remember this\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	printSavedPackageMessagesSummary(&output, root, nil)
	if got := output.String(); !strings.Contains(got, "/var/log/portage/elog/summary.log") || !strings.Contains(got, "less ") {
		t.Fatalf("saved-message reminder = %q", got)
	}
}

func TestPendingConfigUpdatesRecursesDeduplicatesAndHonorsMask(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{
		"etc/._cfg0000_locale.gen",
		"etc/ssh/._cfg0002_sshd_config",
		"etc/masked/._cfg0000_hidden",
		"etc/not-a-config-update",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("new"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &portage.Config{MakeConf: map[string]string{
		"CONFIG_PROTECT":      "/etc /etc/ssh",
		"CONFIG_PROTECT_MASK": "/etc/masked",
	}}
	got, err := pendingConfigUpdates(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/etc/._cfg0000_locale.gen", "/etc/ssh/._cfg0002_sshd_config"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pending=%v want %v", got, want)
	}
}

func TestSummaryIgnoresOrdinaryVersionedLibraryWithoutRegistry(t *testing.T) {
	root := t.TempDir()
	lib := filepath.Join(root, "usr/lib/libdemo.so.1.0")
	if err := os.MkdirAll(filepath.Dir(lib), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lib, []byte("ordinary"), 0644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	printPreservedLibrarySummary(&out, root, filepath.Join(root, "var/db/pkg"))
	if out.Len() != 0 {
		t.Fatalf("unexpected preserved-rebuild advice: %s", out.String())
	}
}

func TestReviewInitScriptsBeforeReboot(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{
		"init.d/._cfg0001_mount-ro", "init.d/._cfg0000_mount-ro",
		"init.d/._cfg0000_netmount", "init.d/._cfg0000_skip",
		"init.d/._cfg0000_bad\x1b[2J", "conf.d/._cfg0000_unrelated",
	} {
		path := filepath.Join(root, "etc", name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("pending"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &portage.Config{MakeConf: map[string]string{"CONFIG_PROTECT_MASK": "/etc/init.d/skip"}}
	var out bytes.Buffer
	printConfigUpdateSummary(&out, root, cfg)
	got := out.String()
	if !strings.Contains(got, "before rebooting") || strings.Count(got, "/etc/init.d/mount-ro") != 1 ||
		!strings.Contains(got, "/etc/init.d/netmount") || !strings.Contains(got, "arise dispatch-conf") {
		t.Fatalf("missing targeted warning: %q", got)
	}
	for _, hidden := range []string{"skip", "unrelated", "\x1b", "._cfg"} {
		if strings.Contains(got, hidden) {
			t.Fatalf("unexpected %q in %q", hidden, got)
		}
	}
	out.Reset()
	cfg.MakeConf["CONFIG_PROTECT_MASK"] = "/etc/init.d"
	printConfigUpdateSummary(&out, root, cfg)
	if strings.Contains(out.String(), "reboot") || !strings.Contains(out.String(), "dispatch-conf") {
		t.Fatalf("unrelated update: %q", out.String())
	}
}
