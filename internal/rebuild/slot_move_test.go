package rebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

// Profile settings can change between installation and removal. Neither
// stale values nor filters should determine which packages are replaced.
func setLifecycleProfile(t *testing.T, cfg *RebuildConfig, eapi, defaults string) {
	t.Helper()
	config := t.TempDir()
	profile := filepath.Join(cfg.RepoDir, "profiles", "active")
	for path, data := range map[string]string{
		filepath.Join(config, "repos.conf"):                 "[test]\nlocation = " + cfg.RepoDir + "\n",
		filepath.Join(config, "make.conf"):                  "FEATURES=\"-*\"\n",
		filepath.Join(cfg.RepoDir, "profiles", "repo_name"): "test\n",
		filepath.Join(profile, "eapi"):                      eapi + "\n",
		filepath.Join(profile, "make.defaults"):             "ARCH=amd64\n" + defaults + "\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(profile, filepath.Join(config, "make.profile")); err != nil {
		t.Fatal(err)
	}
	pc, err := portage.LoadEffectiveConfigWithEnvironment(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg.PortageConfig = pc
}

const unsetLifecycle = `ENV_UNSET="MERGE_TYPE REPLACING_VERSIONS REPLACED_BY_VERSION"`

// PMS 11.1.2 permits a single installation to displace two records.
func TestPMSMultipleReplacements(t *testing.T) {
	t.Parallel()
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			cfg, eb := prefixFixture(t)
			setLifecycleProfile(t, &cfg, api, unsetLifecycle)
			root := filepath.Join(cfg.RootDir, cfg.EPrefix)
			for i, pair := range [][2]string{{"2-r1", "1"}, {"3", "2"}, {"2-r1", "2"}} {
				v, slot := pair[0], pair[1]
				path := filepath.Join(filepath.Dir(eb), "probe-"+v+".ebuild")
				body := "EAPI=" + api + "\nSLOT=" + slot + "\nS=$WORKDIR\n" + `
src_install() {
 echo "$PVR:$SLOT" > "file-$PVR-$SLOT"
 insinto /usr/share
 doins "file-$PVR-$SLOT"
}
pkg_preinst() { echo "pre $PVR:$SLOT [$REPLACING_VERSIONS]" >> "$EROOT/order"; }
pkg_postinst() { echo "post $PVR:$SLOT [$REPLACING_VERSIONS]" >> "$EROOT/order"; }
pkg_prerm() {
 [[ $MERGE_TYPE == source ]] || die "wrong pkg_prerm merge type: $MERGE_TYPE"
 [[ -f $EROOT/usr/share/file-$PVR-$SLOT ]] || die missing-before
 echo "prerm $PVR:$SLOT [$REPLACED_BY_VERSION]" >> "$EROOT/order"
}
pkg_postrm() {
 [[ $MERGE_TYPE == source ]] || die "wrong pkg_postrm merge type: $MERGE_TYPE"
 [[ ! -e $EROOT/usr/share/file-$PVR-$SLOT ]] || die present-after
 echo "postrm $PVR:$SLOT [$REPLACED_BY_VERSION]" >> "$EROOT/order"
}
`
				if err := os.WriteFile(path, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
				cfg.AllowLiveReplacement = i == 2
				if i == 2 {
					if _, err := cfg.installedReplacements("app-misc", "probe", v, slot); err == nil {
						t.Fatal("unapproved slot move accepted")
					}
					cfg.AlsoReplacesSlot = "1"
					preflight := cfg
					preflight.AllowLiveRoot = true
					if err := PreflightPackageContext(t.Context(), "app-misc/probe-"+v, &preflight); err != nil {
						t.Fatal(err)
					}
				}
				if err := RebuildPackage(t.Context(), "app-misc/probe-"+v, &cfg); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(filepath.Join(root, "order"))
			if err != nil {
				t.Fatal(err)
			}
			want := "pre 2-r1:1 []\npost 2-r1:1 []\npre 3:2 []\npost 3:2 []\npre 2-r1:2 [2-r1 3]\nprerm 2-r1:1 [2-r1]\npostrm 2-r1:1 [2-r1]\nprerm 3:2 [2-r1]\npostrm 3:2 [2-r1]\npost 2-r1:2 [2-r1 3]\n"
			if string(data) != want {
				t.Errorf("phase order:\n%s", data)
			}
			for _, p := range []string{filepath.Join(cfg.VdbDir, "app-misc/probe-3"), filepath.Join(root, "usr/share/file-2-r1-1"), filepath.Join(root, "usr/share/file-3-2")} {
				if _, err := os.Stat(p); !os.IsNotExist(err) {
					t.Errorf("obsolete path %s: %v", p, err)
				}
			}
			for file, want := range map[string]string{filepath.Join(cfg.VdbDir, "app-misc/probe-2-r1/SLOT"): "2", filepath.Join(root, "usr/share/file-2-r1-2"): "2-r1:2"} {
				data, err := os.ReadFile(file)
				if err != nil || strings.TrimSpace(string(data)) != want {
					t.Errorf("%s: %s %v", file, data, err)
				}
			}
		})
	}
}
