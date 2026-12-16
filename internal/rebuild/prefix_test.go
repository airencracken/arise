package rebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/merge"
)

func TestPMSPrefixLifecycle(t *testing.T) {
	t.Parallel()
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			t.Parallel()
			cfg, eb := prefixFixture(t)
			source := "EAPI=" + eapi + `
SLOT=0
src_unpack() { mkdir -p "$S"; }
src_configure() {
	cat > configure <<'CONFIG'
#!/bin/bash
if [[ $1 == --help ]]; then echo '--with-sysroot --docdir'; exit; fi
printf '%s\n' "$@" > flags
CONFIG
	chmod +x configure
	econf
	grep -Fx -- "--prefix=$EPREFIX/usr" flags || die "prefix"
	grep -Fx -- "--with-sysroot=$EROOT" flags || die "sysroot"
	grep -Fx -- "--sysconfdir=$EPREFIX/etc" flags || die "sysconfdir"
}
src_install() {
	[[ $EPREFIX == "/opt/test prefix" && $EROOT == "$ROOT$EPREFIX" && $ED == "$D$EPREFIX" && -d $ED ]] || die "incorrect prefix"
	echo hello > payload
	insinto /usr/share/probe
	doins payload
	if [[ $EAPI == 7 ]]; then
		dosym ../share/probe/payload /usr/bin/probe
	else
		dosym -r /usr/share/probe/payload /usr/bin/probe
	fi
}
pkg_preinst() {
	[[ $MERGE_TYPE == source && ${REPLACING_VERSIONS-unset} == "" ]] || die "bad preinst state"
	[[ $(<"$ED/usr/share/probe/payload") == hello ]] || die "bad image"
}
pkg_postinst() {
	[[ $MERGE_TYPE == source && ${REPLACING_VERSIONS-unset} == "" ]] || die "bad postinst state"
	[[ $(<"$EROOT/usr/bin/probe") == hello ]] || die "bad target"
}
pkg_prerm() {
	[[ ${REPLACED_BY_VERSION-unset} == "" ]] || die "bad prerm state"
	[[ -z $ED && -z $D && $EPREFIX == "/opt/test prefix" && $EROOT == "$ROOT$EPREFIX" ]] || die "bad saved roots"
	cat "$EROOT/usr/bin/probe" > "$T/removed" || die "missing payload"
}
pkg_postrm() {
	[[ ${REPLACED_BY_VERSION-unset} == "" ]] || die "bad postrm state"
	[[ ! -e $EROOT/usr/share/probe/payload && ! -L $EROOT/usr/bin/probe ]] || die "payload still present"
	echo done > "$T/postrm" || die
}
`
			if err := os.WriteFile(eb, []byte(source), 0644); err != nil {
				t.Fatal(err)
			}
			if err := RebuildPackage(t.Context(), "app-misc/probe-1", &cfg); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"etc/profile.env", "var/cache/edb/counter"} {
				if _, err := os.Stat(filepath.Join(cfg.RootDir, name)); !os.IsNotExist(err) {
					t.Errorf("unexpected native state %s: %v", name, err)
				}
				if _, err := os.Stat(filepath.Join(cfg.RootDir, cfg.EPrefix, name)); err != nil {
					t.Error(err)
				}
			}
			db := filepath.Join(cfg.VdbDir, "app-misc/probe-1")
			contents, err := os.ReadFile(filepath.Join(db, "CONTENTS"))
			if err != nil || strings.Contains(string(contents), "dir /opt\n") || !strings.Contains(string(contents), "obj /opt/test prefix/usr/share/probe/payload ") {
				t.Fatalf("bad CONTENTS: %s %v", contents, err)
			}
			setLifecycleProfile(t, &cfg, eapi, `REPLACED_BY_VERSION="17 18"`)
			life, err := OpenInstalledLifecycle(db, &cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer life.Close()
			if err := merge.UnmergeWithConfig(t.Context(), merge.UnmergeConfig{
				RootDir: cfg.RootDir, EPrefix: cfg.EPrefix, VDBDir: cfg.VdbDir, PackagePath: db, JournalDir: cfg.JournalDir,
				BeforeRemoval: func() error { return life.Run(t.Context(), "pkg_prerm") },
				AfterRemoval:  func() error { return life.Run(t.Context(), "pkg_postrm") },
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(life.request.TempDir, "removed")); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(life.request.TempDir, "postrm")); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(db); !os.IsNotExist(err) {
				t.Fatalf("VDB entry survived removal: %v", err)
			}
			for _, path := range []string{"usr", "var/db/pkg"} {
				if _, err := os.Stat(filepath.Join(cfg.RootDir, path)); !os.IsNotExist(err) {
					t.Fatalf("unprefixed %s: %v", path, err)
				}
			}
		})
	}
}

func prefixFixture(t *testing.T) (RebuildConfig, string) {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "root")
	cfg := RebuildConfig{
		RootDir: root, EPrefix: "/opt/test prefix/", VdbDir: filepath.Join(root, "opt/test prefix/var/db/pkg"),
		RepoDir: filepath.Join(base, "repo"), WorkDirBase: filepath.Join(base, "work"), DistfilesDir: filepath.Join(base, "distfiles"),
		PhaseLogDir: filepath.Join(base, "logs"), JournalDir: filepath.Join(base, "journals"),
		BrootDir: filepath.Join(base, "build"), PhaseProtocol: true, Repository: "test",
	}
	pkg := filepath.Join(cfg.RepoDir, "app-misc/probe")
	for _, dir := range []string{pkg, filepath.Join(cfg.RepoDir, "eclass"), cfg.VdbDir, cfg.WorkDirBase, cfg.DistfilesDir, filepath.Join(cfg.BrootDir, "var/db/pkg")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	return cfg, filepath.Join(pkg, "probe-1.ebuild")
}

func TestPrefixImageBoundaries(t *testing.T) {
	for _, phase := range []string{"src_install", "pkg_preinst"} {
		t.Run(phase, func(t *testing.T) {
			cfg, eb := prefixFixture(t)
			source := "EAPI=8\nSLOT=0\nS=$WORKDIR\n" + phase + "() { echo escape > \"$D/unprefixed\"; }\n"
			if err := os.WriteFile(eb, []byte(source), 0644); err != nil {
				t.Fatal(err)
			}
			if err := RebuildPackage(t.Context(), "app-misc/probe-1", &cfg); err == nil || !strings.Contains(err.Error(), "outside EPREFIX") {
				t.Fatalf("unexpected result: %v", err)
			}
			if _, err := os.Stat(filepath.Join(cfg.RootDir, "unprefixed")); !os.IsNotExist(err) {
				t.Fatal("unprefixed file committed")
			}
		})
	}
}

func TestPMSPrefixQueryDomains(t *testing.T) {
	cfg, _ := prefixFixture(t)
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			cfg := cfg
			bdb := filepath.Join(cfg.BrootDir, "var/db/pkg")
			if db := cfg.queryVDBs(eapi); db.root != cfg.VdbDir || db.sysroot != cfg.VdbDir || db.broot != bdb {
				t.Fatal(db)
			}
			cfg.SysrootDir = "/"
			want := bdb
			if eapi == "7" {
				want = "/opt/test prefix/var/db/pkg"
			}
			if db := cfg.queryVDBs(eapi); db.sysroot != want {
				t.Fatal(db)
			}
			cfg.SysrootDir = "/sdk"
			want = "/sdk/var/db/pkg"
			if eapi == "7" {
				want = "/sdk/opt/test prefix/var/db/pkg"
			}
			if db := cfg.queryVDBs(eapi); db.sysroot != want {
				t.Fatal(db)
			}
		})
	}
}

func TestPrefixBinaryTargetMismatch(t *testing.T) {
	cfg, _ := prefixFixture(t)
	cfg.PackageDir = t.TempDir()
	path, err := publishBuiltGPKG(t.Context(), &cfg, nil, "app-misc", "probe-1", t.TempDir(), map[string]string{
		"CATEGORY": "app-misc", "PF": "probe-1", "EAPI": "8", "SLOT": "0", "EPREFIX": "/opt/gentoo",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg.EPrefix = ""
	cfg.VdbDir = filepath.Join(cfg.RootDir, "var/db/pkg")
	cfg.BinaryPackagePath = path
	for _, err := range []error{PreflightBinaryPackage("app-misc/probe-1", &cfg), InstallBinaryPackage(t.Context(), "app-misc/probe-1", &cfg)} {
		if err == nil || !strings.Contains(err.Error(), "EPREFIX") {
			t.Fatalf("expected prefix refusal, got %v", err)
		}
	}
	if _, err := os.Stat(cfg.VdbDir); !os.IsNotExist(err) {
		t.Fatal("binary modified native VDB")
	}
}

func TestPMSPrefixSlotBindings(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			cfg, _ := prefixFixture(t)
			cfg.SysrootDir = cfg.RootDir
			cfg.UseFlags = map[string]bool{"ssl": true}
			for db, slot := range map[string]string{
				cfg.VdbDir: "0/1", filepath.Join(cfg.BrootDir, "var/db/pkg"): "0/2",
			} {
				dir := filepath.Join(db, "dev-libs/example-1")
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "SLOT"), []byte(slot), 0644); err != nil {
					t.Fatal(err)
				}
			}
			raw := "dev-libs/example:="
			meta := map[string]string{"EAPI": eapi, "IUSE_EFFECTIVE": "ssl", "BDEPEND": raw, "DEPEND": raw, "RDEPEND": "ssl? ( dev-libs/example:= ) !ssl? ( dev-libs/example:= )"}
			if eapi != "7" {
				meta["IDEPEND"] = raw
			}
			if err := expandBuiltSlotOperators(meta, &cfg); err != nil {
				t.Fatal(err)
			}
			if meta["RDEPEND"] != "ssl? ( dev-libs/example:0/1= ) !ssl? ( dev-libs/example:= )" || meta["DEPEND"] != "dev-libs/example:0/1=" || meta["BDEPEND"] != "dev-libs/example:0/2=" || eapi != "7" && meta["IDEPEND"] != "dev-libs/example:0/2=" {
				t.Errorf("wrong effective bindings: %v", meta)
			}
			cfg.SysrootDir = "/"
			if eapi == "7" {
				cfg.SysrootDir = t.TempDir()
			}
			db := cfg.queryVDBs(eapi)
			provider := filepath.Join(db.sysroot, "dev-libs/example-1")
			if eapi == "7" {
				if err := os.MkdirAll(provider, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(provider, "SLOT"), []byte("0/2"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			meta = map[string]string{"EAPI": eapi, "DEPEND": raw, "RDEPEND": raw}
			if err := expandBuiltSlotOperators(meta, &cfg); err != nil {
				t.Fatal(err)
			}
			if meta["DEPEND"] != "dev-libs/example:0/2=" || meta["RDEPEND"] != meta["DEPEND"] {
				t.Errorf("runtime binding differs from build provider: %v", meta)
			}
		})
	}
}

func TestPMSReplacementPhases(t *testing.T) {
	t.Parallel()
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			t.Parallel()
			cfg, eb := prefixFixture(t)
			source := "EAPI=" + eapi + `
SLOT=0
IUSE="feature"
S=$WORKDIR
src_install() {
	echo "$PVR" > payload
	insinto /usr/share
	doins payload
}
pkg_preinst() { echo "preinst $PVR $MERGE_TYPE ${REPLACING_VERSIONS-unset}" >> "$EROOT/order"; }
pkg_postinst() { echo "postinst $PVR $MERGE_TYPE ${REPLACING_VERSIONS-unset}" >> "$EROOT/order"; }
pkg_prerm() { use feature || die "lost installed USE"; echo "prerm $PVR ${REPLACED_BY_VERSION-unset} $(<"$EROOT/usr/share/payload")" >> "$EROOT/order"; }
pkg_postrm() { echo "postrm $PVR ${REPLACED_BY_VERSION-unset}" >> "$EROOT/order"; }
`
			for _, v := range []string{"1-r2", "2"} {
				path := filepath.Join(filepath.Dir(eb), "probe-"+v+".ebuild")
				if err := os.WriteFile(path, []byte(source), 0644); err != nil {
					t.Fatal(err)
				}
				cfg.AllowLiveUpgrade = v == "2"
				cfg.UseFlags = map[string]bool{"feature": v == "1-r2"}
				if err := RebuildPackage(t.Context(), "app-misc/probe-"+v, &cfg); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(filepath.Join(cfg.RootDir, cfg.EPrefix, "order"))
			const want = "preinst 1-r2 source \npostinst 1-r2 source \npreinst 2 source 1-r2\nprerm 1-r2 2 2\npostrm 1-r2 2\npostinst 2 source 1-r2\n"
			if err != nil || string(data) != want {
				t.Fatalf("phase log %q, want %q: %v", data, want, err)
			}
		})
	}
}

func TestPMSRevisionIdentity(t *testing.T) {
	t.Parallel()
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			t.Parallel()
			for _, pr := range []string{"r01", "r0", "r" + strings.Repeat("8", 36)} {
				cfg, eb := prefixFixture(t)
				pf := "probe-1_rc-" + pr
				eb = filepath.Join(filepath.Dir(eb), pf+".ebuild")
				source := "EAPI=" + eapi + "\nSLOT=0\nS=$WORKDIR\n" + `
src_install() {
	[[ $PV == 1_rc && $P == probe-1_rc && $PR == ` + pr + ` && $PVR == 1_rc-$PR && $PF == probe-$PVR ]] ||
		die "bad identity [$P $PV $PR $PVR $PF]"
	echo "$PF" > "$ED/identity" || die
}
`
				if err := os.WriteFile(eb, []byte(source), 0644); err != nil {
					t.Fatal(err)
				}
				vars := derivedEbuildIdentityVariables(eb)
				if vars["PV"] != "1_rc" || vars["PR"] != pr || vars["PF"] != pf || vars["PVR"] != "1_rc-"+pr {
					t.Errorf("preflight %s: %v", pf, vars)
				}
				if err := RebuildPackage(t.Context(), "app-misc/"+pf, &cfg); err != nil {
					t.Errorf("%s: %v", pf, err)
					continue
				}
				data, err := os.ReadFile(filepath.Join(cfg.RootDir, cfg.EPrefix, "identity"))
				if err != nil || string(data) != pf+"\n" {
					t.Errorf("installed %q: %v", data, err)
				}
			}
		})
	}
}

func TestPMSRequiredSlotBinding(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			cfg, _ := prefixFixture(t)
			cfg.SysrootDir = cfg.RootDir
			cfg.UseFlags = map[string]bool{"ssl": true}
			check := func(expr, want string) {
				t.Helper()
				meta := map[string]string{"EAPI": api, "IUSE_EFFECTIVE": "ssl", "RDEPEND": expr}
				err := expandBuiltSlotOperators(meta, &cfg)
				if want == "" {
					if err == nil || !strings.Contains(err.Error(), "RDEPEND") {
						t.Errorf("%q without a usable provider produced %q, %v", expr, meta["RDEPEND"], err)
					}
				} else if err != nil || meta["RDEPEND"] != want {
					t.Errorf("%q: got %q, %v, want %q", expr, meta["RDEPEND"], err, want)
				}
			}
			provider := func(version, slot string) {
				t.Helper()
				path := filepath.Join(cfg.VdbDir, "cat/lib-"+version)
				if err := os.MkdirAll(path, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, "SLOT"), []byte(slot+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			check("ssl? ( cat/lib:= )", "")
			check("!ssl? ( cat/lib:= )", "!ssl? ( cat/lib:= )")
			check("cat/lib:*", "cat/lib:*")
			provider("1", "3")
			check("cat/lib:=", "cat/lib:3/3=")
			check("cat/lib:4=", "")
			check("cat/lib:=[ssl=]", "")
			for _, slot := range []string{"", "4/", "4/5/6", "4/5 cat/other"} {
				provider("2", slot)
				check("cat/lib:=", "")
			}
			provider("2", "4/5")
			check("cat/lib:=", "cat/lib:4/5=")
			provider("2-r0", "7/8")
			check("cat/lib:=", "")
			check("cat/lib:4=", "cat/lib:4/5=")
		})
	}
}
