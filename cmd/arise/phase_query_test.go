package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/phaseproto"
)

// GTK 2's eautoreconf loops over automake versions in src_prepare. A
// userpriv worker cannot traverse a private directory containing Arise.
// Remove access after launch so this also exercises replacement during a
// self-update, without needing root or a real portage account.
func TestPhaseQueryPrivateExecutable(t *testing.T) {
	tmp := t.TempDir()
	private := filepath.Join(tmp, "private")
	if err := os.Mkdir(private, 0700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(private, "arise")
	if err := os.Symlink(exe, helper); err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(tmp, "host")
	dir := filepath.Join(host, "dev-build/automake-1.19")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SLOT"), []byte("1.19\n"), 0644); err != nil {
		t.Fatal(err)
	}
	ebuild := filepath.Join(tmp, "gtk+-2.24.33-r4.ebuild")
	source := `EAPI=8
src_prepare() {
	# Package code may use low-numbered descriptors.
	exec 4</dev/null || die
	if (( EUID )); then
		chmod 000 "$T/private" || die
	else
		mv "$T/private" "$T/replaced" || die
	fi
	[[ ! -x $T/private/arise ]] || die "helper path still accessible"
	local pv selected=
	for pv in 1.20 1.19; do
		if has_version -b "=dev-build/automake-${pv}*"; then
			selected=$pv
			break
		else
			[[ $? == 1 ]] || die "automake query failed"
		fi
	done
	[[ $selected == 1.19 ]] || die "cannot find the latest automake"
	[[ $(best_version -b dev-build/automake) == dev-build/automake-1.19 ]] || die "wrong BROOT"
	[[ -z $(best_version -r dev-build/automake) ]] || die "used BROOT for ROOT"
}`
	if err := os.WriteFile(ebuild, []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(private, 0700)
	r := phaseproto.Request{Protocol: phaseproto.Version, Command: "run_phase", ID: "gtk-autoreconf", Phase: "src_prepare",
		Ebuild: ebuild, EAPI: "8", WorkDir: tmp, SourceDir: tmp, TempDir: tmp,
		QueryHelper: helper, QueryRootVDB: t.TempDir(), QueryBrootVDB: host}
	if events, err := phaseproto.RunBashWorker(t.Context(), r); err != nil {
		t.Fatalf("dynamic query: %v\n%+v", err, events)
	}
}

func TestRunPhaseQueryUsesSelectedDomainAndInstalledUse(t *testing.T) {
	rootVDB, brootVDB := filepath.Join(t.TempDir(), "root"), filepath.Join(t.TempDir(), "broot")
	path := filepath.Join(brootVDB, "dev-libs", "sample-2")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"SLOT": "0", "repository": "gentoo", "USE": "ssl", "IUSE": "ssl"} {
		if err := os.WriteFile(filepath.Join(path, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("___ARISE_QUERY_ROOT_VDB", rootVDB)
	t.Setenv("___ARISE_QUERY_BROOT_VDB", brootVDB)
	if code := runPhaseQuery([]string{"has-version", "b", "dev-libs/sample[ssl]", ""}); code != 0 {
		t.Fatalf("has-version exit = %d", code)
	}
	if code := runPhaseQuery([]string{"has-version", "r", "dev-libs/sample", ""}); code != 0 {
		t.Fatalf("valid false query exit = %d", code)
	}
	if code := runPhaseQuery([]string{"has-version", "invalid", "dev-libs/sample", ""}); code != 2 {
		t.Fatalf("invalid domain exit = %d", code)
	}
}

func TestRunPhaseQueryAcceptsOlderParentButPrefersReservedControls(t *testing.T) {
	for _, name := range []string{"QUERY_ROOT_VDB", "QUERY_BROOT_VDB"} {
		t.Setenv("___ARISE_"+name, "")
		if err := os.Unsetenv("___ARISE_" + name); err != nil {
			t.Fatal(err)
		}
		t.Setenv("ARISE_"+name, t.TempDir())
	}
	for _, domain := range []string{"r", "b", "d"} {
		if code := runPhaseQuery([]string{"has-version", domain, "dev-libs/absent", ""}); code != 0 {
			t.Fatalf("older parent's %s query failed: %d", domain, code)
		}
	}
	t.Setenv("___ARISE_QUERY_SYSROOT_VDB", "")
	if code := runPhaseQuery([]string{"has-version", "d", "dev-libs/absent", ""}); code != 2 {
		t.Fatal("empty SYSROOT fell back to ROOT")
	}
	t.Setenv("___ARISE_QUERY_ROOT_VDB", "")
	if code := runPhaseQuery([]string{"has-version", "r", "dev-libs/absent", ""}); code != 2 {
		t.Fatal("malformed reserved controls fell back to an application variable")
	}
}
