package main

import (
	"bytes"
	"debug/elf"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/preserved"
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

func TestSummaryChecksOnlyRecordedConsumers(t *testing.T) {
	root := t.TempDir()
	vdb := filepath.Join(root, "var/db/pkg")
	binary, err := os.ReadFile("/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	file, err := elf.NewFile(bytes.NewReader(binary))
	if err != nil {
		t.Skip("needs a dynamically linked /bin/sh")
	}
	defer file.Close()
	names, err := file.ImportedLibraries()
	if err != nil || len(names) == 0 {
		t.Skip("needs a dynamically linked /bin/sh")
	}
	name := names[0]
	write := func(path string, data []byte) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	lib := "/usr/lib/" + name
	write(lib, []byte("preserved"))
	write("var/lib/portage/preserved_libs_registry", []byte(fmt.Sprintf(`{"dev-libs/example:0":["dev-libs/example-1","7",[%q]]}`, lib)))
	write("/bin/tool", binary)
	write("/bin/unindexed", binary)
	write("/bin/stale", []byte("changed"))
	if err := os.Symlink("/bin/sh", filepath.Join(root, "bin/escape")); err != nil {
		t.Fatal(err)
	}
	// A summary must not probe every file listed in CONTENTS. Full rebuild
	// selection must still discover real consumers missing from NEEDED.ELF.2.
	write("var/db/pkg/cat/unindexed-1/CONTENTS", []byte("obj /bin/unindexed abc 1\n"))
	write("var/db/pkg/cat/client-1/CONTENTS", []byte("obj /bin/tool abc 1\n"))
	row := func(path string) string { return "X86_64;" + path + ";;;other.so," + name + ";x86_64\n" }
	write("var/db/pkg/cat/client-1/NEEDED.ELF.2", []byte(row("/bin/tool")+row("/bin/tool")))
	write("var/db/pkg/cat/stale-1/NEEDED.ELF.2", []byte(row("/bin/missing")+row("/bin/stale")+row("/bin/escape")))
	write("var/db/pkg/cat/other-1/NEEDED.ELF.2", []byte("X86_64;/bin/tool;;;"+name+".extra;x86_64\n"))
	var out bytes.Buffer
	printPreservedLibrarySummary(&out, root, vdb)
	got := out.String()
	if strings.Count(got, "cat/client-1") != 1 || strings.Contains(got, "cat/unindexed-1") || strings.Contains(got, "cat/stale-1") || strings.Contains(got, "cat/other-1") || !strings.Contains(got, "@preserved-rebuild") {
		t.Fatalf("summary = %q", got)
	}
	gotFull, err := preserved.RebuildNeeded(root, vdb)
	if err != nil || !reflect.DeepEqual(gotFull, []string{"cat/client-1", "cat/unindexed-1"}) {
		t.Fatalf("full scan = %v, %v", gotFull, err)
	}
	write("var/db/pkg/cat/stale-1/NEEDED.ELF.2", []byte("broken\n"))
	out.Reset()
	printPreservedLibrarySummary(&out, root, vdb)
	if !strings.Contains(out.String(), "warning") || !strings.Contains(out.String(), lib) {
		t.Fatalf("incomplete inventory = %q", out.String())
	}
}
