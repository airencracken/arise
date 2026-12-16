package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func writeInfoAsset(t *testing.T, name, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestPMSUseDescriptions(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"scope", "fallback", "batch", "invalid", "malformed", "links"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				parent, overlay, _ := infoFixture(t, api)
				global := filepath.Join(overlay, "profiles/use.desc")
				local := filepath.Join(overlay, "profiles/use.local.desc")
				inherited := filepath.Join(parent, "profiles/use.local.desc")
				writeInfoAsset(t, filepath.Join(parent, "profiles/use.desc"), "ssl - global SSL\nX - display server\n")
				writeInfoAsset(t, inherited, "# inherited\ncat/pkg:ssl - package support\ncat/old:ssl - old server\n")
				writeInfoAsset(t, global, "# overlay\n\nssl - general - keep # fragment\n")
				writeInfoAsset(t, local, "# specific\ncat/pkg:ssl - custom server\n")
				args := []string{"--use-desc", "overlay"}
				check := func(code int, want string, keys ...string) {
					t.Helper()
					got, status := captureInfoOutput(t, func() int { return runInfoQuery(append(args, keys...)) })
					if status != code || got != want {
						t.Errorf("%v: got %d %q, want %d %q", keys, status, got, code, want)
					}
				}
				switch mode {
				case "scope":
					check(0, "ssl - general - keep # fragment\ncat/pkg:ssl - custom server\ncat/old:ssl - old server\n", "ssl", "cat/pkg:ssl", "cat/old:ssl")
				case "fallback":
					check(0, "cat/another:ssl - general - keep # fragment\ncat/another:X - display server\n", "cat/another:ssl", "cat/another:X")
					args[1] = "gentoo"
					check(0, "cat/pkg:ssl - package support\n", "cat/pkg:ssl")
				case "batch":
					*jsonOutput = true
					rows := machineRows(t, "info", "use-desc", 0, func() int {
						return runInfoQuery(append(args, "cat/pkg:ssl", "cat/another:ssl", "cat/old:ssl", "cat/pkg:ssl"))
					})
					if len(rows) != 4 || rows[0]["query"] != "cat/pkg:ssl" || rows[0]["name"] != "cat/pkg:ssl" || rows[0]["description"] != "custom server" || rows[0]["path"] != local || rows[0]["line"] != float64(2) || rows[1]["name"] != "ssl" || rows[1]["path"] != global || rows[2]["path"] != inherited || rows[3]["name"] != "cat/pkg:ssl" {
						t.Fatal(rows)
					}
					check(1, "", "ssl", "unlisted")
				case "invalid":
					check(2, "")
					for _, key := range []string{"-ssl", "cat/pkg-1:ssl", "pkg:ssl", "cat/pkg:0:ssl", "../pkg:ssl", "cat/pkg[abc]:ssl", "cat/pkg:", "cat/pkg::repo:ssl"} {
						check(2, "", key)
					}
					check(1, "", "ssl", "absent")
				case "malformed":
					writeInfoAsset(t, local, "cat/pkg:ssl missing separator\n")
					check(1, "", "cat/pkg:ssl")
					check(0, "X - display server\n", "X")
					writeInfoAsset(t, global, "ssl - \n")
					check(1, "", "ssl")
				case "links":
					if err := os.Rename(local, local+".real"); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink("use.local.desc.real", local); err != nil {
						t.Fatal(err)
					}
					check(0, "cat/pkg:ssl - custom server\n", "cat/pkg:ssl")
					if err := os.Remove(local + ".real"); err != nil {
						t.Fatal(err)
					}
					check(1, "", "cat/pkg:ssl")
				}
			})
		}
	}
}

func TestPMSLicensePaths(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"inherit", "override", "links", "invalid", "missing", "empty", "directory", "dangling", "fifo", "escape"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				parent, overlay, _ := infoFixture(t, api)
				primary := filepath.Join(overlay, "licenses/GPL-2")
				inherited := filepath.Join(parent, "licenses/GPL-2")
				second := filepath.Join(overlay, "licenses/Test+v1.0")
				writeInfoAsset(t, second, "<p>Terms</p>")
				query := func(names ...string) int {
					return runInfoQuery(append([]string{"--license-path", "overlay"}, names...))
				}
				want := inherited
				switch mode {
				case "inherit":
				case "override":
					writeInfoAsset(t, primary, "custom terms")
					want = primary
				case "links":
					if err := os.Symlink("Test+v1.0", primary); err != nil {
						t.Fatal(err)
					}
					want = primary
				default:
					key := "GPL-2"
					var err error
					switch mode {
					case "missing":
						key = "Absent"
					case "invalid":
						key = "../profiles/repo_name"
					case "empty":
						writeInfoAsset(t, primary, "")
					case "directory":
						err = os.Mkdir(primary, 0755)
					case "dangling":
						err = os.Symlink("Absent", primary)
					case "fifo":
						err = syscall.Mkfifo(primary, 0600)
					case "escape":
						err = os.Symlink(inherited, primary)
					}
					if err != nil {
						t.Fatal(err)
					}
					for _, json := range []bool{false, true} {
						*jsonOutput = json
						out, code := captureInfoOutput(t, func() int { return query("Test+v1.0", key) })
						if code != 1 || out != "" {
							t.Errorf("partial result, exit %d: %q", code, out)
						}
					}
					return
				}
				out, status := captureInfoOutput(t, func() int { return query("GPL-2", "Test+v1.0") })
				if status != 0 || out != strings.Join([]string{want, second, ""}, "\n") {
					t.Fatalf("exit %d %q", status, out)
				}
				*jsonOutput = true
				rows := machineRows(t, "info", "license-path", 0, func() int { return query("Test+v1.0", "GPL-2") })
				if len(rows) != 2 || rows[0]["path"] != second || rows[1]["path"] != want {
					t.Fatal(rows)
				}
			})
		}
	}
}

func TestInfoUseExpandDescriptions(t *testing.T) {
	parent, overlay, _ := infoFixture(t, "9")
	writeInfoAsset(t, filepath.Join(parent, "profiles/desc/abi_x86.desc"), "64 - inherited ABI\n")
	writeInfoAsset(t, filepath.Join(overlay, "profiles/desc/abi_x86.desc"), "32 - overlay ABI\n")
	writeInfoAsset(t, filepath.Join(parent, "profiles/desc/python_targets.desc"), "python3_14 - python build\n")
	writeInfoAsset(t, filepath.Join(parent, "profiles/desc/python.desc"), "targets_python3_14 - shorter prefix\n")
	writeInfoAsset(t, filepath.Join(overlay, "profiles/use.local.desc"), "cat/pkg:abi_x86_64 - local ABI\n")
	out, code := captureInfoOutput(t, func() int {
		return runInfoQuery([]string{"--use-desc", "overlay", "cat/pkg:abi_x86_64", "cat/other:abi_x86_64", "abi_x86_32", "python_targets_python3_14"})
	})
	want := "cat/pkg:abi_x86_64 - local ABI\ncat/other:abi_x86_64 - inherited ABI\nabi_x86_32 - overlay ABI\npython_targets_python3_14 - python build\n"
	if code != 0 || out != want {
		t.Errorf("exit %d: %q", code, out)
	}
}

// The 23.0 profile masks a flag forced by the base profile. Split-/usr
// profiles undo that mask and force the flag again.
func TestPMSInfoGlobalUse(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, layout := range []string{"merged", "split"} {
			t.Run(api+"/"+layout, func(t *testing.T) {
				t.Setenv("USE", "-removed custom")
				repo, _, _ := infoFixture(t, api)
				dir := filepath.Join(repo, "profiles")
				write := func(name, text string) { writeInfoAsset(t, filepath.Join(dir, name), text) }
				write("base/make.defaults", "USE=\"split-usr removed acl\"\nUSE_EXPAND=\"VIDEO_CARDS\"\nVIDEO_CARDS=\"test\"\n")
				write("base/use.force", "split-usr\n")
				write("merged/parent", "../base\n")
				write("merged/use.force", "-split-usr\n")
				write("merged/use.mask", "split-usr\n")
				write("split/parent", "../merged\n")
				write("split/use.mask", "-split-usr\n")
				write("split/use.force", "split-usr\n")
				if err := os.Symlink(filepath.Join(dir, layout), filepath.Join(*portageConfigRoot, "make.profile")); err != nil {
					t.Fatal(err)
				}
				want := "acl custom video_cards_test"
				if layout == "split" {
					want = "acl custom split-usr video_cards_test"
				}
				out, code := captureInfoOutput(t, func() int { return runInfoQuery([]string{"--value", "USE"}) })
				if code != 0 || out != want+"\n" {
					t.Errorf("USE = %q (%d), want %q", out, code, want)
				}
				*jsonOutput = true
				rows := machineRows(t, "info", "value", 0, func() int { return runInfoQuery([]string{"--value", "USE*"}) })
				if len(rows) < 2 || rows[0]["name"] != "USE" || rows[0]["value"] != want {
					t.Fatalf("USE wildcard: %v", rows)
				}
			})
		}
	}
}
