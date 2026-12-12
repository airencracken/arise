package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dsnet/compress/bzip2"
)

func TestKernelRemovalOnlyAllowsInformationalDelegate(t *testing.T) {
	dir := filepath.Join(cleanupFixture(t), "sys-kernel", "gentoo-sources-7.1.3")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	wrapper := "# Gentoo\nEAPI=\"8\"\nETYPE=\"sources\"\ninherit kernel-2\npkg_postrm() {\n\tkernel-2_pkg_postrm\n}\n"
	body := "\n[[ ${ETYPE} == headers ]] && return 0\n[[ -e ${EROOT}/usr/src/linux-${KV_FULL} ]] || return 0\newarn \"Locally modified files remain.\"\n}\n"
	eclass := "\nkernel-2_pkg_postrm() {" + body
	if err := os.MkdirAll(filepath.Join(*repoPath, "eclass"), 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	env := func(value string) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, "environment.bz2"))
		if err != nil {
			t.Fatal(err)
		}
		w, err := bzip2.NewWriter(f, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "repository"), "gentoo\n")
	write(filepath.Join(dir, "CONTENTS"), "")
	file := filepath.Join(dir, "gentoo-sources-7.1.3.ebuild")
	write(file, wrapper)
	source := filepath.Join(*repoPath, "eclass", "kernel-2.eclass")
	write(source, eclass)
	env("declare -- ETYPE=sources\n")
	if err := validateUninstallVDB(dir); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{wrapper + wrapper, wrapper + "pkg_prerm() { true; }\n", strings.Replace(wrapper, "kernel-2_pkg_postrm", "kernel-2_pkg_postrm; other", 1)} {
		write(file, bad)
		if validateUninstallVDB(dir) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	write(file, wrapper)
	write(source, strings.Replace(eclass, "Locally", "$(other)", 1))
	if validateUninstallVDB(dir) == nil {
		t.Fatal("accepted substituted warning")
	}
	saved := "\nkernel-2_pkg_postrm () \n{ " + body + "\npkg_postrm () \n{ \n    kernel-2_pkg_postrm\n}\n"
	env(saved)
	if err := validateUninstallVDB(dir); err != nil {
		t.Fatal(err)
	}
	env(strings.Replace(saved, "ewarn", "other", 1))
	if validateUninstallVDB(dir) == nil {
		t.Fatal("accepted custom saved implementation")
	}
	env(saved)
	write(filepath.Join(dir, "repository"), "unrelated\n")
	if validateUninstallVDB(dir) == nil {
		t.Fatal("approved different repository")
	}
}
