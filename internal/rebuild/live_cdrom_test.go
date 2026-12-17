//go:build live_portage

package rebuild

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

// Exercise the real eclass with two local disc directories. The worker
// receives the indexed property, while the ebuild inherits it from cdrom.
func TestLiveInteractiveCDROM(t *testing.T) {
	repo := os.Getenv("ARISE_LIVE_GENTOO_REPO")
	if repo == "" {
		repo = "/var/db/repos/gentoo"
	}
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			cfg, file := prefixFixture(t)
			cfg.SourceEAPI, cfg.SourceProperties = api, "interactive"
			for _, name := range []string{"cdrom.eclass", "portability.eclass"} {
				content, err := os.ReadFile(filepath.Join(repo, "eclass", name))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(cfg.RepoDir, "eclass", name), content, 0644); err != nil {
					t.Fatal(err)
				}
			}
			cfg.ConfigRoot = t.TempDir()
			cfg.PortageConfig = &portage.Config{
				ConfigRoot:      cfg.ConfigRoot,
				PackageEnvRules: []portage.PackageUseRule{{Atom: "app-misc/probe", Flags: []string{"discs"}}},
			}
			if err := os.Mkdir(filepath.Join(cfg.ConfigRoot, "env"), 0755); err != nil {
				t.Fatal(err)
			}
			var env string
			for _, disc := range []string{"1", "2"} {
				root := t.TempDir()
				if err := os.WriteFile(filepath.Join(root, "Disc"+disc), []byte(disc), 0644); err != nil {
					t.Fatal(err)
				}
				env += "CD_ROOT_" + disc + "=\"" + root + "\"\n"
			}
			if err := os.WriteFile(filepath.Join(cfg.ConfigRoot, "env", "discs"), []byte(env), 0644); err != nil {
				t.Fatal(err)
			}
			body := "EAPI=" + api + `
inherit cdrom
SLOT=0
S=$WORKDIR
src_unpack() {
	cdrom_get_cds disc1 disc2
	cat "$CDROM_ABSMATCH" > payload || die
	cdrom_load_next_cd
	cat "$CDROM_ABSMATCH" >> payload || die
}
src_compile() { :; }
src_install() { insinto /usr/share && doins payload || die; }
`
			if err := os.WriteFile(file, []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
			const cpv = "app-misc/probe-1"
			if err := PreflightPackage(cpv, &cfg); err != nil {
				t.Fatal(err)
			}
			if err := RebuildPackage(t.Context(), cpv, &cfg); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(filepath.Join(cfg.RootDir, cfg.EPrefix, "usr/share/payload")); err != nil || string(data) != "12" {
				t.Fatalf("disc content = %q, %v", data, err)
			}
		})
	}
}
