package rebuild

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPMSMetadataInvariance(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct{ name, key, command string }{
				{"runtime", "RDEPEND", "RDEPEND=cat/other"},
				{"properties", "PROPERTIES", "PROPERTIES=interactive"},
				{"clear", "DEPEND", "unset DEPEND"},
				{"flags", "IUSE", "IUSE=extra"},
				{"description", "DESCRIPTION", "DESCRIPTION=changed"},
				{"homepage", "HOMEPAGE", "HOMEPAGE=https://changed.invalid"},
				{"inherited", "INHERITED", "INHERITED=bogus"},
				{"phases", "", "pkg_postinst() { :; }"},
				{"stable", "", "RDEPEND='  cat/one   cat/two  '"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					cfg, path := prefixFixture(t)
					cfg.SelectedIUSE = "ssl"
					source := "EAPI=" + api + "\nSLOT=0\nS=$WORKDIR\nDESCRIPTION=probe\nIUSE=ssl\nDEPEND=cat/build\nRDEPEND='cat/one cat/two'\nPROPERTIES=live\nsrc_install() { " + tc.command + "; echo proof > \"$ED/proof\" || die; }\n"
					if err := os.WriteFile(path, []byte(source), 0644); err != nil {
						t.Fatal(err)
					}
					const cpv = "app-misc/probe-1"
					err := RebuildPackage(t.Context(), cpv, &cfg)
					if tc.key != "" {
						if err == nil || !strings.Contains(err.Error(), tc.key) {
							t.Errorf("expected %s drift: %v", tc.key, err)
						}
						for _, target := range []string{filepath.Join(cfg.VdbDir, cpv), filepath.Join(cfg.RootDir, cfg.EPrefix, "proof")} {
							if _, err := os.Stat(target); !os.IsNotExist(err) {
								t.Errorf("published %s: %v", target, err)
							}
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					if tc.name == "phases" {
						raw, err := os.ReadFile(filepath.Join(cfg.VdbDir, cpv, "DEFINED_PHASES"))
						got := strings.Fields(string(raw))
						slices.Sort(got)
						if err != nil || !slices.Equal(got, []string{"install", "postinst"}) {
							t.Fatalf("saved phases %q %v", raw, err)
						}
					}
					if raw, err := os.ReadFile(filepath.Join(cfg.VdbDir, cpv, "RDEPEND")); err != nil || strings.Join(strings.Fields(string(raw)), " ") != "cat/one cat/two" {
						t.Fatalf("runtime deps %q %v", raw, err)
					}
				})
			}
		})
	}
}
