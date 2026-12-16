package vdb

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestReadEAPIPreservesIdentifier(t *testing.T) {
	dir := t.TempDir()
	if got, err := ReadEAPI(dir); err != nil || got != "0" {
		t.Fatalf("legacy entry: %q %v", got, err)
	}
	for raw, want := range map[string]string{"": "", "9\n": "9", "8": "8", "09\n": "09", "9 \n": "9 ", "7\n8\n": "7\n8", "future\n": "future"} {
		if err := os.WriteFile(filepath.Join(dir, "EAPI"), []byte(raw), 0644); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadEAPI(dir); err != nil || got != want {
			t.Errorf("read %q: %q %v", raw, got, err)
		}
	}
}

func TestReadEAPIRejectsSpecialFiles(t *testing.T) {
	for _, kind := range []string{"link", "fifo", "directory"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "EAPI")
			var err error
			switch kind {
			case "link":
				err = os.Symlink("missing", file)
			case "fifo":
				err = syscall.Mkfifo(file, 0600)
			case "directory":
				err = os.Mkdir(file, 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			if level, err := ReadEAPI(dir); err == nil {
				t.Fatalf("treated %s as EAPI %q", kind, level)
			}
		})
	}
}

func TestPMSInventoryEAPI(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app-misc/probe-1")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"CONTENTS": "", "SLOT": "0", "repository": "test", "RDEPEND": "app-misc/poison"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "EAPI")
	for _, raw := range []string{"7", "8\n", "9\n", "09\n", "9 \n", " 8", "7\n\n", "future", "", "9\r\n"} {
		if err := os.WriteFile(path, []byte(raw), 0644); err != nil {
			t.Fatal(err)
		}
		valid := raw == "7" || raw == "8\n" || raw == "9\n"
		listed, err := InstalledIdentities(t.Context(), root)
		if err != nil || (len(listed) == 1) != valid {
			t.Errorf("EAPI %q listed %d: %v", raw, len(listed), err)
		}
		if raw != "" {
			if packages, err := Scan(root); (err == nil) != valid || (len(packages) == 1) != valid {
				t.Errorf("EAPI %q full scan records %d: %v", raw, len(packages), err)
			}
		}
		state, err := ScanResolverState(root)
		if (err == nil) != valid || (len(state) == 1) != valid {
			t.Errorf("EAPI %q resolver records %d: %v", raw, len(state), err)
		}
		records, issues, err := ScanWithIssues(t.Context(), root, true)
		if err != nil || (len(records) == 1) != valid || (len(issues) == 0) != valid || (!valid && (len(issues) != 1 || issues[0].Path != path)) {
			t.Errorf("EAPI %q diagnostic records %d issues %v: %v", raw, len(records), issues, err)
		}
	}
}

// A damaged field must not hide the reason that the resolver cannot use
// the package. A second, healthy record remains available for diagnosis.
func TestPMSInventoryEAPIDamagedFields(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, name := range []string{"SLOT", "repository", "BUILD_TIME", "COUNTER", "missing-slot", "multiple"} {
				t.Run(name, func(t *testing.T) {
					root := t.TempDir()
					bad := filepath.Join(root, "app-misc/probe-2")
					for _, dir := range []string{bad, filepath.Join(root, "app-misc/probe-1")} {
						if err := os.MkdirAll(dir, 0755); err != nil {
							t.Fatal(err)
						}
						fields := map[string]string{"CONTENTS": "", "EAPI": api + "\n", "SLOT": "0", "repository": "test"}
						if dir == bad {
							fields["EAPI"] = "0" + api + "\n"
							switch name {
							case "missing-slot":
								delete(fields, "SLOT")
							case "SLOT", "repository":
								fields[name] = ""
							case "multiple":
								fields["BUILD_TIME"], fields["COUNTER"] = "bad", "bad"
							default:
								fields[name] = "bad"
							}
						}
						for file, data := range fields {
							if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0644); err != nil {
								t.Fatal(err)
							}
						}
					}
					for _, contents := range []bool{false, true} {
						pkgs, issues, err := ScanWithIssues(t.Context(), root, contents)
						if err != nil || len(pkgs) != 1 || pkgs[0].CPV() != "app-misc/probe-1" || len(issues) != 1 ||
							issues[0].Path != filepath.Join(bad, "EAPI") || issues[0].Package == nil ||
							issues[0].Package.CPV() != "app-misc/probe-2" ||
							issues[0].Package.Slot != "" || issues[0].Package.Repository != "" {
							t.Errorf("contents=%t: packages %v, issues %v, error %v", contents, pkgs, issues, err)
						}
						if got, err := scanPackages(root, contents); err == nil || len(got) != 0 {
							t.Errorf("contents=%t: used partial state %v, error %v", contents, got, err)
						}
					}
				})
			}
		})
	}
}

func TestPMSInstalledNames(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			root := t.TempDir()
			want := []string{"cat/pkg---1", "category/last--1"}
			bad := []string{"+name/package-1", "-name/package-1", ".name/package-1", "cat/pkg-1-2", "cat/pkg-1a_alpha2-r4-3", "category/+name-1", "category/m.id-1", "last\n/package-1", "category/last\n-1"}
			for _, cpv := range append(bad, want...) {
				dir := filepath.Join(root, cpv)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				for k, v := range map[string]string{"EAPI": api, "SLOT": "0", "repository": "test", "CONTENTS": ""} {
					if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			records, issues, err := ScanWithIssues(t.Context(), root, false)
			if err != nil || len(records) != len(want) || len(issues) != len(bad) {
				t.Fatalf("inventory %v, issues %v: %v", records, issues, err)
			}
			identities, err := InstalledIdentities(t.Context(), root)
			if err != nil || len(identities) != len(want) {
				t.Fatalf("identities %v: %v", identities, err)
			}
			for i, cpv := range want {
				if records[i].CPV() != cpv || identities[i].CPV() != cpv {
					t.Errorf("expected %s, inventory %s, identity %s", cpv, records[i].CPV(), identities[i].CPV())
				}
			}
		})
	}
}

func TestPMSInventoryNames(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Run("long-names", func(t *testing.T) { checkLongInventoryNames(t, api) })
			for field, invalid := range map[string][]string{"SLOT": {"0/", "0/-bad", "0/one/two", "+bad"}, "repository": {"-bad", "repo-1", "bad.name"}} {
				for _, value := range invalid {
					root := t.TempDir()
					dir := filepath.Join(root, "cat/pkg-1")
					if err := os.MkdirAll(dir, 0755); err != nil {
						t.Fatal(err)
					}
					fields := map[string]string{"EAPI": api, "SLOT": "1/abi", "repository": "gentoo", "CONTENTS": ""}
					fields[field] = value
					for k, v := range fields {
						if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0644); err != nil {
							t.Fatal(err)
						}
					}
					records, issues, err := ScanWithIssues(t.Context(), root, false)
					if err != nil || len(records) != 0 || len(issues) != 1 || issues[0].Path != filepath.Join(dir, field) {
						t.Errorf("%s %q: %v %v %v", field, value, records, issues, err)
					}
					for _, contents := range []bool{false, true} {
						if _, err := scanPackages(root, contents); err == nil {
							t.Errorf("accepted incomplete inventory for %s %q", field, value)
						}
					}
					got, err := InstalledIdentities(t.Context(), root)
					if err != nil || len(got) != 0 {
						t.Errorf("invalid %s %q listed: %v %v", field, value, got, err)
					}
				}
			}
		})
	}
}

func checkLongInventoryNames(t *testing.T, api string) {
	root := t.TempDir()
	dir := filepath.Join(root, "cat/pkg-1")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	// PMS 3.1 forbids fixed name lengths, including for slots and repositories.
	long := strings.Repeat("x", (1<<16)+1)
	slot, repo := long+"/"+long, "repo-"+long
	for field, value := range map[string]string{"EAPI": api, "SLOT": slot + "\n", "repository": repo + "\n", "CONTENTS": ""} {
		if err := os.WriteFile(filepath.Join(dir, field), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	records, issues, err := ScanWithIssues(t.Context(), root, false)
	if err != nil || len(issues) != 0 || len(records) != 1 || records[0].Repository != repo || records[0].Slot != long || records[0].Subslot != long {
		t.Fatalf("full scan of long names returned %d packages, %d issues, error %v", len(records), len(issues), err)
	}
	got, err := InstalledIdentities(t.Context(), root)
	if err != nil || len(got) != 1 || got[0].Repository != repo || got[0].CPV() != "cat/pkg-1" {
		t.Errorf("identity scan of long names returned %d packages, error %v", len(got), err)
	}
	for field, value := range map[string]string{"SLOT": slot + "!", "repository": repo + "-1"} {
		path := filepath.Join(dir, field)
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
		if got, err := InstalledIdentities(t.Context(), root); err != nil || len(got) != 0 {
			t.Errorf("invalid suffix in %s returned %d packages, error %v", field, len(got), err)
		}
		if err := os.WriteFile(path, original, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Truncate(filepath.Join(dir, "repository"), 8<<20); err != nil {
		t.Fatal(err)
	}
	if got, err := InstalledIdentities(t.Context(), root); err != nil || len(got) != 0 {
		t.Errorf("sparse repository field returned %d packages, error %v", len(got), err)
	}
}
