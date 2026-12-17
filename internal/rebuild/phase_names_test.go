package rebuild

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
	"github.com/dsnet/compress/bzip2"
)

func TestPortagePhaseNames(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			cfg, db, write := configFixture(t, eapi)
			for _, names := range []string{"config prerm postrm prepare", "pkg_config pkg_prerm pkg_postrm src_prepare", "-"} {
				write("DEFINED_PHASES", []byte(names+"\n"))
				life, err := OpenInstalledLifecycle(db, &cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer life.Close()
				if names == "-" {
					if life.HasPhase("pkg_config") {
						t.Fatal("explicit empty phase set ignored")
					}
					continue
				}
				for _, name := range []string{"pkg_config", "pkg_prerm", "pkg_postrm"} {
					if !life.HasPhase(name) {
						t.Errorf("%q did not select %s", names, name)
					}
				}
				if life.HasPhase("pkg_prepare") || life.HasPhase("pkg_info") {
					t.Fatal("selected nonexistent lifecycle phase")
				}
				if err := life.Run(t.Context(), "pkg_config"); err != nil {
					t.Fatal(err)
				}
				if got, err := os.ReadFile(filepath.Join(life.request.TempDir, "ran")); err != nil || string(got) != "pkg_config" {
					t.Fatalf("saved hook: %q, %v", got, err)
				}
			}
		})
	}
}

func configFixture(t *testing.T, eapi string) (RebuildConfig, string, func(string, []byte)) {
	t.Helper()
	cfg, _ := prefixFixture(t)
	db := filepath.Join(cfg.VdbDir, "app-misc/probe-1")
	if err := os.MkdirAll(db, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(file string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(db, file), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("SLOT", []byte("0\n"))
	write("repository", []byte("test\n"))
	write("EAPI", []byte(eapi+"\n"))
	write("probe-1.ebuild", []byte("EAPI="+eapi+"\nSLOT=0\npkg_config() { die 're-sourced stored ebuild'; }\n"))
	var compressed bytes.Buffer
	writer, err := bzip2.NewWriter(&compressed, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("EAPI=" + eapi + "\n" + `pkg_config ()
{
	printf '%s' "$EBUILD_PHASE_FUNC" > "$T/ran" || die
}
`)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	write("environment.bz2", compressed.Bytes())
	write("DEFINED_PHASES", []byte("config"))
	write("CONTENTS", nil)
	return cfg, db, write
}

func TestPMSConfigDependencies(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			cfg, db, write := configFixture(t, eapi)
			write("USE", []byte("tls"))
			write("IUSE", []byte("tls debug"))
			write("DEPEND", []byte("dev-build/gone"))
			write("RDEPEND", []byte("|| ( debug? ( dev-libs/debug ) >=dev-libs/lib-2:0/2=[tls=] )"))
			write("PDEPEND", []byte("tls? ( dev-libs/plugin )"))
			install := func(root, pf, slot, use string) {
				t.Helper()
				dir := filepath.Join(root, "dev-libs", pf)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				for key, value := range map[string]string{"CONTENTS": "", "SLOT": slot, "repository": "test", "EAPI": eapi, "IUSE": "tls", "USE": use} {
					if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			check := func(want string) {
				t.Helper()
				life, err := OpenInstalledLifecycle(db, &cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer life.Close()
				err = life.Run(t.Context(), "pkg_config")
				data, statErr := os.ReadFile(filepath.Join(life.request.TempDir, "ran"))
				if _, err := os.Stat(filepath.Join(life.workDir, "lifecycle.environment")); !os.IsNotExist(err) {
					t.Errorf("unexpected saved config environment: %v", err)
				}
				if want == "" {
					if err != nil || statErr != nil || string(data) != "pkg_config" {
						t.Errorf("valid hook: %v %q %v", err, data, statErr)
					}
				} else if err == nil || !strings.Contains(err.Error(), want) || !os.IsNotExist(statErr) {
					t.Errorf("want %s before dispatch, got %v and marker %q (%v)", want, err, data, statErr)
				}
			}
			install(filepath.Join(cfg.BrootDir, "var/db/pkg"), "lib-2", "0/2", "tls")
			install(cfg.VdbDir, "lib-1", "0/2", "tls")
			install(cfg.VdbDir, "lib-2", "0/3", "tls")
			install(cfg.VdbDir, "lib-3", "0/2", "")
			check("RDEPEND")
			install(cfg.VdbDir, "lib-3", "0/2", "tls")
			check("PDEPEND")
			install(cfg.VdbDir, "plugin-1", "0", "")
			check("")
			write("PDEPEND", []byte("!dev-libs/plugin"))
			check("!dev-libs/plugin")
			// An unreadable provider cannot prove a blocker's absence.
			if err := os.WriteFile(filepath.Join(cfg.VdbDir, "dev-libs/plugin-1/EAPI"), []byte("999"), 0644); err != nil {
				t.Fatal(err)
			}
			check("EAPI")
			write("PDEPEND", []byte("debug? ( !dev-libs/plugin )"))
			check("")
			write("PDEPEND", []byte("dev-libs/lib[-implicit]"))
			if err := os.WriteFile(filepath.Join(cfg.VdbDir, "dev-libs/lib-3/IUSE_EFFECTIVE"), []byte("tls implicit"), 0644); err != nil {
				t.Fatal(err)
			}
			check("")
			write("PDEPEND", []byte("${RDEPEND}"))
			check("PDEPEND")
			tabletest.Observe(t, eapi, "8.1", "pkg_config", "Satisfied dependency classes", "RDEPEND, PDEPEND", "observed")
		})
	}
}
