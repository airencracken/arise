package rebuild

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInteractiveSourcePreflight(t *testing.T) {
	const conditional = "cdinstall? ( interactive )"
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range []struct {
			name, properties string
			cdinstall        bool
			wantError        string
		}{
			{"none", "", false, ""},
			{"inactive", conditional, false, ""},
			{"active", conditional, true, ""},
			{"always", "interactive", false, ""},
			{"unknown", "interactive unsupported", true, "unsupported enabled PROPERTY"},
		} {
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				cfg, file := prefixFixture(t)
				cfg.UseFlags = map[string]bool{"cdinstall": tc.cdinstall}
				body := fmt.Sprintf("EAPI=%s\nSLOT=0\nIUSE=cdinstall\nPROPERTIES=%q\nS=$WORKDIR\nsrc_compile() { :; }\n", api, tc.properties)
				if err := os.WriteFile(file, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
				err := PreflightPackage("app-misc/probe-1", &cfg)
				if tc.wantError != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantError) || !strings.Contains(err.Error(), `"unsupported"`) {
						t.Fatalf("expected refusal for unknown property, got %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// PMS 7.3.5 permits the declaration. Only the installed pkg_config may
// prompt (9.1.14), even when the build was launched from a terminal.
func TestInteractiveInstalledConfig(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			cfg, file := prefixFixture(t)
			cfg.UseFlags = map[string]bool{"cdinstall": true}
			body := "EAPI=" + api + `
SLOT=0
IUSE=cdinstall
PROPERTIES="cdinstall? ( interactive )"
S=$WORKDIR
src_unpack() {
	if read -r -t 1 reply; then die "source received input"; fi
	if { : </dev/tty; } 2>/dev/null; then die "source inherited terminal"; fi
}
src_compile() { :; }
src_install() {
	echo payload > probe && insinto /usr/share && doins probe || die
}
pkg_config() {
	IFS= read -r reply || die "no config input"
	printf 'configured %s\n' "$reply"
}
`
			if err := os.WriteFile(file, []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
			const cpv = "app-misc/probe-1"
			if err := RebuildPackage(t.Context(), cpv, &cfg); err != nil {
				t.Fatal(err)
			}
			life, err := OpenInstalledLifecycle(filepath.Join(cfg.VdbDir, cpv), &cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer life.Close()
			input, err := os.CreateTemp(t.TempDir(), "input")
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			if _, err := input.WriteAt([]byte("choice\n"), 0); err != nil {
				t.Fatal(err)
			}
			output, err := os.CreateTemp(t.TempDir(), "output")
			if err != nil {
				t.Fatal(err)
			}
			defer output.Close()
			if err := life.Configure(t.Context(), input, output, output); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(output.Name()); err != nil || string(data) != "configured choice\n" {
				t.Fatalf("config output = %q, %v", data, err)
			}
		})
	}
}

// A package that cannot proceed without a prompt must fail before merge.
func TestInteractiveSourceReadFailure(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			cfg, file := prefixFixture(t)
			body := "EAPI=" + api + `
SLOT=0
PROPERTIES=interactive
S=$WORKDIR
src_unpack() { read -r reply || die "missing media"; }
src_install() { echo unexpected > "$ED/probe" || die; }
`
			if err := os.WriteFile(file, []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
			const cpv = "app-misc/probe-1"
			err := RebuildPackage(t.Context(), cpv, &cfg)
			if err == nil || !strings.Contains(err.Error(), "missing media") {
				t.Fatalf("expected unpack failure, got %v", err)
			}
			for _, path := range []string{filepath.Join(cfg.VdbDir, cpv), filepath.Join(cfg.RootDir, cfg.EPrefix, "probe")} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Errorf("expected no %s after failure, got %v", path, err)
				}
			}
		})
	}
}
