package rebuild

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/dsnet/compress/bzip2"
)

func TestPortagePhaseNames(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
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
