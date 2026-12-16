package merge

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// PMS 13.3.3. The installed names, not just the policy verdict, must
// follow the rule order. Include exact paths, descendants and near misses.
func TestPMSProtection(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, prefix := range []string{"", "/opt/test prefix"} {
				name := "native"
				if prefix != "" {
					name = "prefix"
				}
				t.Run(name, func(t *testing.T) {
					root, image := t.TempDir(), t.TempDir()
					eroot, ed := filepath.Join(root, prefix), filepath.Join(image, prefix)
					check := func(err error) {
						t.Helper()
						if err != nil {
							t.Fatal(err)
						}
					}
					write := func(dir, rel, body string, mode os.FileMode) {
						t.Helper()
						path := filepath.Join(dir, rel)
						check(os.MkdirAll(filepath.Dir(path), 0755))
						check(os.WriteFile(path, []byte(body), mode))
					}
					cfg := MergeConfig{Category: "cat", Package: "probe", Version: "1", RootDir: root, EPrefix: prefix, VdbDir: filepath.Join(eroot, "var/db/pkg"), JournalDir: t.TempDir(), VDBMetadata: map[string]string{"EAPI": api, "EPREFIX": prefix, "SLOT": "0"},
						ConfigProtect: []string{"/etc", "/var/app", "/etc/masked/nested"}, ConfigProtectMask: []string{"/etc/file", "/etc/masked"}}
					check(os.MkdirAll(cfg.VdbDir, 0755))
					cases := []struct{ rel, old, dest string }{
						{"etcetera/tool", "local", "etcetera/tool"},
						{"etc/new", "", "etc/new"},
						{"etc/same", "default", "etc/same"},
						{"etc/file", "local", "etc/file"},
						{"etc/file2", "local", "etc/._cfg0000_file2"},
						{"etc/masked/nested/tool", "local", "etc/masked/nested/tool"},
						{"etc/masked-next/tool", "local", "etc/masked-next/._cfg0000_tool"},
						{"var/app", "local", "var/._cfg0000_app"},
						{"var/app2", "local", "var/app2"},
						{"etc/custom", "local", "etc/._cfg0002_custom"},
					}
					for i, tc := range cases {
						if tc.old != "" {
							write(eroot, tc.rel, tc.old, 0600)
						}
						write(ed, tc.rel, "default", 0644)
						stamp := time.Unix(1700000000, int64(i)*100000001)
						check(os.Chtimes(filepath.Join(ed, tc.rel), stamp, stamp))
					}
					write(eroot, "etc/._cfg0000_custom", "default", 0600)
					check(os.Symlink("missing", filepath.Join(eroot, "etc/._cfg0001_custom")))
					write(eroot, "etc/._cfg0003_custom", "reserved", 0600)
					check(Merge(t.Context(), image, cfg))
					contents, err := os.ReadFile(filepath.Join(cfg.VdbPath(), "CONTENTS"))
					check(err)
					var previous time.Time
					for _, tc := range cases {
						src, err := os.Stat(filepath.Join(ed, tc.rel))
						check(err)
						dest := filepath.Join(eroot, tc.dest)
						got, err := os.ReadFile(dest)
						check(err)
						st, err := os.Stat(dest)
						check(err)
						if string(got) != "default" || st.Mode().Perm() != src.Mode().Perm() || !st.ModTime().Equal(src.ModTime()) || st.ModTime().Before(previous) {
							t.Errorf("incorrect payload, mode or timestamp for %s: %q %v", tc.dest, got, st)
						}
						previous = st.ModTime()
						owned := func(rel string) bool {
							return strings.Contains(string(contents), "obj "+filepath.Join("/", prefix, rel)+" ")
						}
						if !owned(tc.dest) {
							t.Errorf("missing %q in CONTENTS", tc.dest)
						}
						if tc.dest != tc.rel {
							local, err := os.ReadFile(filepath.Join(eroot, tc.rel))
							check(err)
							if string(local) != tc.old || owned(tc.rel) {
								t.Errorf("%s: changed user file or claimed ownership", tc.rel)
							}
						} else if _, err := os.Lstat(filepath.Join(filepath.Dir(dest), "._cfg0000_"+filepath.Base(dest))); !os.IsNotExist(err) {
							t.Errorf("unexpected update for %s: %v", tc.dest, err)
						}
					}
					if link, err := os.Readlink(filepath.Join(eroot, "etc/._cfg0001_custom")); err != nil || link != "missing" {
						t.Errorf("replaced earlier pending link %q %v", link, err)
					}
				})
			}
		})
	}
}

func TestRegularComparisonBoundaries(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, size := range []int{0, 1, 32767, 32768, 32769, 65536, 65537, 1048577} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			data := bytes.Repeat([]byte{0}, size)
			for _, p := range []string{a, b} {
				if err := os.WriteFile(p, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if ok, err := sameRegularFile(a, b); err != nil || !ok {
				t.Fatalf("equal %v %v", ok, err)
			}
			if size > 0 {
				data[size-1] = 1
			} else {
				data = append(data, 1)
			}
			if err := os.WriteFile(b, data, 0600); err != nil {
				t.Fatal(err)
			}
			if ok, err := sameRegularFile(a, b); err != nil || ok {
				t.Fatalf("different %v %v", ok, err)
			}
		})
	}
}

func TestRegularMergeNoRedirect(t *testing.T) {
	dir := t.TempDir()
	file, link := filepath.Join(dir, "file"), filepath.Join(dir, "link")
	if err := os.WriteFile(file, []byte("user"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if _, err := sameRegularFile(file, link); err == nil {
		t.Error("compared redirected target")
	}
	if _, err := sameRegularFile(link, file); err == nil {
		t.Error("compared redirected source")
	}
	if _, err := md5File(link); err == nil {
		t.Error("hashed redirected file")
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := sameRegularFile(file, fifo); err == nil {
		t.Error("compared a FIFO as a regular file")
	}
	src := filepath.Join(dir, "source")
	if err := os.WriteFile(src, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, file} {
		if _, err := copyFile(src, path, 0600, time.Now(), nil, nil); err == nil {
			t.Errorf("overwrote unexpected destination %s", path)
		}
	}
	if _, err := copyFile(link, filepath.Join(dir, "copy"), 0600, time.Now(), nil, nil); err == nil {
		t.Error("copied redirected source")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "user" {
		t.Errorf("changed user data %q %v", data, err)
	}
}

func BenchmarkCompareProtectedFile(b *testing.B) {
	for _, size := range []int{512, 1 << 20, 8 << 20} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			dir := b.TempDir()
			x, y := filepath.Join(dir, "x"), filepath.Join(dir, "y")
			for _, path := range []string{x, y} {
				if err := os.WriteFile(path, make([]byte, size), 0600); err != nil {
					b.Fatal(err)
				}
			}
			b.SetBytes(int64(size))
			b.ReportAllocs()
			for b.Loop() {
				if yes, err := sameRegularFile(x, y); err != nil || !yes {
					b.Fatalf("compare %t %v", yes, err)
				}
			}
		})
	}
}
