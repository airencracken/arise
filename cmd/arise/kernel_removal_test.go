package main

import (
	"bytes"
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

func TestSavedGentooRemovalHooks(t *testing.T) {
	for _, tc := range []struct{ cpv, preamble, hook, body string }{
		{"sys-kernel/gentoo-sources-7.3.8", "# test\nEAPI=\"8\"\n\nETYPE=\"sources\"\ninherit check-reqs kernel-2\n", "kernel-2_pkg_postrm", "kernel-2_pkg_postrm () \n{ \n    [[ ${ETYPE} == headers ]] && return 0;\n    [[ -e ${EROOT}/usr/src/linux-${KV_FULL} ]] || return 0;\n    ewarn \"Locally modified files remain.\"\n}\n"},
		{"dev-lang/rust-bin-1.99.1", "# test\nEAPI=8\n", "eselect rust cleanup", ""},
	} {
		t.Run(tc.cpv, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), tc.cpv)
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			write := func(file, text string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			snapshot := func(text string) {
				t.Helper()
				var buf bytes.Buffer
				w, err := bzip2.NewWriter(&buf, nil)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = w.Write([]byte(text)); err != nil {
					t.Fatal(err)
				}
				if err = w.Close(); err != nil {
					t.Fatal(err)
				}
				write("environment.bz2", buf.String())
			}
			write("CONTENTS", "")
			write("repository", "gentoo\n")
			file := filepath.Base(dir) + ".ebuild"
			stored := tc.preamble + "pkg_postrm() {\n\t" + tc.hook + "\n}\n"
			write(file, stored)
			header := "# ARISE_PHASE_STATE_V3\n# ARISE_LIFECYCLE_PHASES pkg_postinst pkg_postrm\n"
			saved := header + header + "declare -- DEFINED_PHASES=\"src_install pkg_postinst pkg_postrm\"\n" + tc.body + "pkg_postrm () \n{ \n    " + tc.hook + "\n}\n"
			snapshot(saved)
			if err := validateUninstallVDB(dir); err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{saved + saved, saved + "pkg_prerm () { true; }\n", strings.ReplaceAll(saved, tc.hook, tc.hook+"; unexpected"), strings.Replace(saved, "pkg_postinst pkg_postrm", "pkg_postinst", 1)} {
				snapshot(bad)
				if validateUninstallVDB(dir) == nil {
					t.Fatal("accepted an altered lifecycle")
				}
			}
			snapshot(saved)
			write(file, strings.Replace(stored, tc.hook, tc.hook+"; unexpected", 1))
			if validateUninstallVDB(dir) == nil {
				t.Fatal("accepted custom wrapper")
			}
			write(file, stored)
			write("repository", "other")
			if validateUninstallVDB(dir) == nil {
				t.Fatal("accepted unrelated repository")
			}
		})
	}
}
