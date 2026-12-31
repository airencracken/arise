package main

import (
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
)

func TestPrefixProcess(t *testing.T) {
	if os.Getenv("ARISE_TEST_PREFIX_PROCESS") != "1" {
		return
	}
	if host, ok := os.LookupEnv("ARISE_TEST_HOST_PREFIX"); ok {
		builtInPrefix = host
	}
	os.Args = append([]string{"arise"}, flag.Args()...)
	main()
	os.Exit(0)
}

func TestPrefixCLI(t *testing.T) {
	root := t.TempDir()
	const prefix = "/opt/gentoo"
	target := filepath.Join(root, prefix)
	write := func(path, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, rec := range []string{filepath.Join(root, "var/db/pkg/app-misc/example-9"), filepath.Join(target, "var/db/pkg/app-misc/example-2")} {
		write(filepath.Join(rec, "SLOT"), "0\n")
		write(filepath.Join(rec, "EAPI"), "8\n")
		write(filepath.Join(rec, "repository"), "gentoo\n")
	}
	write(filepath.Join(target, "usr/share/example"), "hi")
	write(filepath.Join(target, "var/db/pkg/app-misc/example-2/CONTENTS"), "obj /opt/gentoo/usr/share/example 49f68a5c8493ec2c0bf489821c21fc3b 0\n")
	world := filepath.Join(target, "var/lib/portage/world")
	write(world, "app-misc/example\n")
	write(filepath.Join(target, "etc/portage/make.conf"), "ARCH=amd64\nACCEPT_KEYWORDS=amd64\nACCEPT_LICENSE=\"*\"\nFEATURES=\"-userpriv -network-sandbox\"\n")
	repo := filepath.Join(target, "var/db/repos/gentoo")
	for _, path := range []string{filepath.Join(repo, "eclass"), filepath.Join(target, "var/tmp"), filepath.Join(target, "var/cache/distfiles")} {
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(repo, "profiles/repo_name"), "gentoo\n")
	write(filepath.Join(repo, "profiles/categories"), "app-misc\n")
	write(filepath.Join(repo, "metadata/layout.conf"), "masters =\n")
	const metadata = "EAPI=8\nSLOT=0\nKEYWORDS=amd64\nDESCRIPTION=Probe\nLICENSE=MIT\n"
	const blocker = metadata + "RDEPEND=!!app-misc/example:0\n"
	write(filepath.Join(repo, "metadata/md5-cache/app-misc/blocker-1"), blocker)
	write(filepath.Join(repo, "app-misc/blocker/blocker-1.ebuild"), blocker)
	write(filepath.Join(repo, "metadata/md5-cache/app-misc/probe-1"), metadata+"DEFINED_PHASES=install\n")
	write(filepath.Join(repo, "app-misc/probe/probe-1.ebuild"), metadata+`
S="${WORKDIR}"
src_install() {
	[[ $EPREFIX == /opt/gentoo && $ED == "$D/opt/gentoo" ]] || die prefix
	echo hi > hello
	insinto /usr/share
	doins hello
}
`)
	// Require a package installed only in an SDK with no ebuild on the
	// target. The planner, independent audit and real worker must agree.
	sdk := t.TempDir()
	installBuildRecord(t, sdk, "dev-libs/sdk-only-1", "")
	const sdkMetadata = metadata + "DEPEND==dev-libs/sdk-only-1\n"
	write(filepath.Join(repo, "metadata/md5-cache/app-misc/sdk-1"), sdkMetadata+"DEFINED_PHASES=install\n")
	write(filepath.Join(repo, "app-misc/sdk/sdk-1.ebuild"), sdkMetadata+`
S="${WORKDIR}"
src_install() {
	has_version -d "=dev-libs/sdk-only-1" || die "missing SDK library"
	if has_version -r "=dev-libs/sdk-only-1"; then die "SDK library leaked into target"; fi
	echo sdk > sdk
	insinto /usr/share
	doins sdk
}
`)
	// Keep the build host separate from both the target and the SDK.
	// Never acquire the VDB lock held by a parent Arise self-build.
	host := t.TempDir()
	var sysroot string
	run := func(offset string, code int, args ...string) string {
		t.Helper()
		command := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^TestPrefixProcess$", "--"}, args...)...)
		command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "ROOT=" + root, "EPREFIX=" + offset, "ARISE_TEST_HOST_PREFIX=" + host, "ARISE_TEST_PREFIX_PROCESS=1", "NO_COLOR=1"}
		if sysroot != "" {
			command.Env = append(command.Env, "SYSROOT="+sysroot)
		}
		data, err := command.CombinedOutput()
		if command.ProcessState == nil || command.ProcessState.ExitCode() != code {
			t.Fatalf("%q: %v\n%s", args, err, data)
		}
		return strings.TrimSpace(string(data))
	}
	for name, value := range map[string]string{"ROOT": root, "EROOT": target, "EPREFIX": prefix, "PORTAGE_CONFIGROOT": target, "VDB_PATH": filepath.Join(target, "var/db/pkg")} {
		if got := run(prefix+"/", 0, "info", "--value", name); got != value {
			t.Fatalf("%s: got %q want %q", name, got, value)
		}
	}
	if got := run(prefix, 0, "installed", "--best", "app-misc/example"); got != "app-misc/example-2" {
		t.Fatal(got)
	}
	run(prefix, 0, "installed", "--check", "app-misc/example")
	for _, bad := range []string{"relative", "/../bad", "/opt/../"} {
		run(bad, 2, "installed", "--best", "app-misc/example")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	run("/link", 2, "installed", "--best", "app-misc/example")
	for _, args := range [][]string{{"app-misc/probe"}, {"--resume"}, {"config", "app-misc/example"}, {"--pretend", "--vdb-dir", filepath.Join(root, "var/db/pkg"), "uninstall", "app-misc/example"},
		{"--pretend", "--world-file", filepath.Join(root, "var/lib/portage/world"), "unmerge", "app-misc/example"},
		{"--pretend", "--binpkg-dir", filepath.Join(root, "var/cache/binpkgs"), "uninstall", "app-misc/example"},
		{"--pretend", "--journal-dir", filepath.Join(root, "var/tmp"), "uninstall", "app-misc/example"},
		{"--pretend", "--portage-config-root", filepath.Join(root, "etc/portage"), "remove", "app-misc/example"},
		{"deselect", "app-misc/example"}, {"--deselect", "app-misc/example"}, {"-k", "app-misc/probe"}, {"-K", "--vdb-dir", filepath.Join(root, "var/db/pkg"), "app-misc/probe"}, {"-K", "--world-file", filepath.Join(root, "var/lib/portage/world"), "app-misc/probe"}} {
		if !strings.Contains(run(prefix, 2, args...), "EPREFIX") {
			t.Errorf("missing refusal for %v", args)
		}
	}
	run(prefix, 0, "index")
	// An explicit target must respect the installed slot selected in
	// the Prefix world file, even without @world on the command line.
	write(world, "app-misc/example:0\n")
	if out := run(prefix, 1, "-p", "app-misc/blocker"); !strings.Contains(out, "selected by world") {
		t.Fatalf("unprotected Prefix selection: %s", out)
	}
	// An unreadable world file must prevent automatic removal, while
	// unrelated rescue previews should still be possible.
	if err := os.Remove(world); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(world, 0755); err != nil {
		t.Fatal(err)
	}
	run(prefix, 0, "-p", "app-misc/probe")
	for _, name := range []string{"@world", "app-misc/blocker"} {
		if out := run(prefix, 1, "-p", name); !strings.Contains(out, "load world set") {
			t.Fatalf("missing world read error for %s: %s", name, out)
		}
	}
	if err := os.Remove(world); err != nil {
		t.Fatal(err)
	}
	write(world, "app-misc/example\n")
	run(prefix, 0, "-p", "app-misc/probe")
	// A native tree cannot supply a missing Prefix license, even with
	// ACCEPT_LICENSE="*". Restoring the file should not require reindexing.
	write(filepath.Join(root, "var/db/repos/gentoo/licenses/MIT"), "native terms")
	if out := run(prefix, 1, "-B", "app-misc/probe"); !strings.Contains(out, "--license-path") || !strings.Contains(out, "MIT") {
		t.Fatalf("missing Prefix license diagnostic: %s", out)
	}
	license := filepath.Join(repo, "licenses/MIT")
	write(license, "Prefix terms")
	run(prefix, 0, "-B", "app-misc/probe")
	sysroot = sdk
	run(prefix, 0, "-p", "app-misc/sdk")
	run(prefix, 0, "-B", "app-misc/sdk")
	archive := filepath.Join(target, "var/cache/binpkgs/app-misc/probe/probe-1-1.gpkg.tar")
	fields, err := binpkg.ReadMetadata(t.Context(), archive)
	if err != nil || string(fields["EPREFIX"]) != prefix+"\n" {
		t.Fatalf("GPKG EPREFIX %q, %v", fields["EPREFIX"], err)
	}
	image := t.TempDir()
	if err := binpkg.ExtractGPKG(t.Context(), archive, image, binpkg.GPKGPolicy{Extraction: binpkg.DefaultExtractionPolicy}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(image, "opt/gentoo/usr/share/hello")); err != nil || string(data) != "hi\n" {
		t.Fatalf("image: %q, %v", data, err)
	}
	if data, err := os.ReadFile(world); err != nil || string(data) != "app-misc/example\n" {
		t.Fatalf("world changed: %q, %v", data, err)
	}
	for _, path := range []string{"usr", "var/lib/arise", "opt/gentoo/usr/share/hello", "opt/gentoo/var/db/pkg/app-misc/probe-1"} {
		if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
			t.Errorf("unexpected write to %s", path)
		}
	}

	sysroot = ""
	write(filepath.Join(root, "var/cache/edb/counter"), "1789")
	write(filepath.Join(root, "etc/profile.env"), "keep")
	write(filepath.Join(root, "var/lib/portage/preserved_libs_registry"), "native")
	write(filepath.Join(target, "var/log/emerge.log"), "")
	// Binary rescue has to keep working when source assets disappear.
	if err := os.Rename(license, license+".offline"); err != nil {
		t.Fatal(err)
	}
	run(prefix, 0, "-pK", "app-misc/probe")
	if _, err := os.Stat(filepath.Join(target, "usr/share/hello")); !os.IsNotExist(err) {
		t.Fatalf("pretend wrote a payload: %v", err)
	}
	run(prefix, 0, "-K", "app-misc/probe")
	run(prefix, 0, "installed", "--check", "app-misc/probe")
	run(prefix, 0, "-K1", "app-misc/probe")
	for name, want := range map[string]string{
		"var/cache/edb/counter": "1789", "etc/profile.env": "keep", "var/lib/portage/preserved_libs_registry": "native",
		"opt/gentoo/usr/share/hello": "hi\n", "opt/gentoo/var/db/pkg/app-misc/probe-1/EPREFIX": prefix + "\n",
		"opt/gentoo/var/lib/portage/world": "app-misc/example\napp-misc/probe\n",
	} {
		if got, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(got) != want {
			t.Errorf("%s: %q, want %q (%v)", name, got, want, err)
		}
	}
	for _, name := range []string{"usr", "var/lib/arise", "var/lib/portage/world", "var/db/pkg/app-misc/probe-1"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Errorf("unexpected native write to %s: %v", name, err)
		}
	}
}

func TestPrefixConfig(t *testing.T) {
	prefix := t.TempDir()
	record := filepath.Join(prefix, "var/db/pkg/app-misc/example-2")
	for _, path := range []string{record, filepath.Join(prefix, "etc/portage")} {
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(record, name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{"SLOT": "0", "EAPI": "9", "repository": "gentoo", "CONTENTS": "", "example-2.ebuild": "", "environment.bz2": "never source this"} {
		write(name, value)
	}
	check := func(code int, want string, flags ...string) {
		t.Helper()
		args := append([]string{"-test.run=^TestPrefixProcess$", "--", "--pretend"}, flags...)
		cmd := exec.CommandContext(t.Context(), os.Args[0], append(args, "config", "app-misc/example")...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + prefix, "ROOT=/", "EPREFIX=" + prefix, "ARISE_TEST_PREFIX_PROCESS=1", "NO_COLOR=1"}
		data, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || !strings.Contains(string(data), want) {
			t.Fatalf("%v expected %d and %q: %v\n%s", flags, code, want, err, data)
		}
	}
	check(1, "EPREFIX")
	write("EPREFIX", "/other\n")
	check(1, "does not match")
	write("EPREFIX", prefix+"\n")
	check(0, "Would run pkg_config")
	check(2, "EPREFIX", "--vdb-dir", t.TempDir())
	check(2, "EPREFIX", "--portage-config-root", t.TempDir())
	env := filepath.Join(record, "environment.bz2")
	if err := os.Rename(env, env+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(env+".old", env); err != nil {
		t.Fatal(err)
	}
	check(1, "regular environment.bz2")
	other := t.TempDir()
	if err := os.Rename(record, filepath.Join(other, "saved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, "saved"), record); err != nil {
		t.Fatal(err)
	}
	if err := validatePrefixConfigRecord(prefix, record); err == nil || !strings.Contains(err.Error(), "resolves to") {
		t.Fatalf("redirected record: %v", err)
	}
}

func TestPrefixProtectionQueries(t *testing.T) {
	root := t.TempDir()
	prefix := "/opt/test prefix"
	eroot := filepath.Join(root, prefix)
	dir := filepath.Join(eroot, "etc/portage")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	run := func(want int, stdin string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^TestPrefixProcess$", "--"}, args...)...)
		cmd.Env = []string{"ARISE_TEST_PREFIX_PROCESS=1", "PATH=" + os.Getenv("PATH"), "HOME=" + root, "ROOT=" + root, "EPREFIX=" + prefix, "NO_COLOR=1"}
		cmd.Stdin = strings.NewReader(stdin)
		data, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
			t.Fatalf("%q: want exit %d: %v\n%s", args, want, err, data)
		}
		return strings.TrimSpace(string(data))
	}
	config := filepath.Join(dir, "make.conf")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(config, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	keep := filepath.Join(eroot, "etc/keep")
	masked := filepath.Join(eroot, "etc/masked/skip")
	other := filepath.Join(eroot, "etc/masked-sibling")
	write("CONFIG_PROTECT=\"/etc\"\nCONFIG_PROTECT_MASK=\"/etc/masked\"\n")
	if got := run(0, "", "info", "--is-protected", keep, masked); got != keep {
		t.Errorf("paths %q", got)
	}
	if got := run(0, keep+"\n"+masked+"\n"+other+"\n", "info", "--filter-protected"); got != keep+"\n"+other {
		t.Errorf("filtered paths %q", got)
	}
	run(1, "", "info", "--is-protected", masked)
	run(2, "", "info", "--is-protected", filepath.Join(root, "etc/keep"))
	run(2, "", "info", "--is-protected", filepath.Join(eroot+"-sibling", "etc/keep"))
	write("CONFIG_PROTECT=\"/\"\n")
	if got := run(0, "", "info", "--is-protected", other); got != other {
		t.Errorf("root rule %q", got)
	}
	write("CONFIG_PROTECT=\"/etc\"\nCONFIG_PROTECT_MASK=\"/\"\n")
	run(1, "", "info", "--is-protected", keep)
	// A rescue root may have no selected profile yet.
	write("CONFIG_PROTECT=\"/etc /opt\"\nCONFIG_PROTECT=\"-/opt /srv\"\nCONFIG_PROTECT_MASK=\"/etc/masked\"\nCONFIG_PROTECT_MASK=\"/etc/generated\"\n")
	if got := run(0, "", "info", "--is-protected", keep, masked, filepath.Join(eroot, "opt/excluded"), filepath.Join(eroot, "srv/keep")); got != keep+"\n"+filepath.Join(eroot, "srv/keep") {
		t.Errorf("profileless paths %q", got)
	}
	write("CONFIG_PROTECT=\"-*\"\n")
	run(1, "", "info", "--is-protected", keep)
	write("ARCH=amd64\n")
	run(0, "", "info", "--is-protected", keep)

	repo := t.TempDir()
	profile := filepath.Join(repo, "profiles", "test")
	if err := os.MkdirAll(profile, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "repos.conf"), []byte("[test]\nlocation = "+repo+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(profile, filepath.Join(dir, "make.profile")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "eapi"), []byte("8\n"), 0644); err != nil {
		t.Fatal(err)
	}
	write("CONFIG_PROTECT=\"/etc\"\nCONFIG_PROTECT=\"-*\"\n")
	run(1, "", "info", "--is-protected", keep)
	write("ARCH=amd64\n")
	run(0, "", "info", "--is-protected", keep)
}

func TestMountedPrefixDiagnostics(t *testing.T) {
	root := t.TempDir()
	const prefix = "/opt/dev kit"
	target := filepath.Join(root, prefix)
	write := func(file, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(code int, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^TestPrefixProcess$", "--"}, args...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "ROOT=" + root, "EPREFIX=" + prefix, "NO_COLOR=1", "ARISE_TEST_PREFIX_PROCESS=1"}
		out, _ := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code {
			t.Errorf("%v expected %d: %s", args, code, out)
		}
		return string(out)
	}
	write(filepath.Join(target, "etc/portage/make.conf"), "ARCH=amd64\n")
	write(filepath.Join(root, "usr/bin/perl"), "outside\n")
	write(filepath.Join(root, "var/cache/edb/mtimedb"), "invalid outside queue")
	db := filepath.Join(target, "var/db/pkg")
	for cpv, path := range map[string]string{"dev-lang/perl-5.40": "/usr/bin/perl", "cat/driver-1": "/usr/lib64/xorg/modules/input/test.so", "cat/kernel-1": "/lib/modules/6.15/extra/driver.ko.zst"} {
		for key, body := range map[string]string{"EAPI": "8", "SLOT": "0", "repository": "gentoo", "EPREFIX": prefix, "CONTENTS": "dir /opt\nobj " + prefix + path + " 49f68a5c8493ec2c0bf489821c21fc3b 0\n"} {
			write(filepath.Join(db, cpv, key), body)
		}
	}
	for set, atom := range map[string]string{"@x11-module-rebuild": "cat/driver:0", "@module-rebuild": "cat/kernel:0"} {
		if out := run(0, "sets", set); !strings.Contains(out, atom) {
			t.Errorf("%s: %s", set, out)
		}
	}
	if out := run(1, "--json", "doctor", "rescue"); !strings.Contains(out, "dev-lang/perl-5.40") || strings.Contains(out, "mtimedb") {
		t.Errorf("wrong root: %s", out)
	}
	if out := run(1, "doctor", "rescue"); strings.Contains(out, "arise rescue plan") || !strings.Contains(out, "Gentoo Prefix") || !strings.Contains(out, "installed --check") {
		t.Error(out)
	}
	write(filepath.Join(target, "usr/bin/perl"), "inside\n")
	if out := run(0, "doctor", "rescue"); !strings.Contains(out, target) || !strings.Contains(out, db) {
		t.Error(out)
	}
	var report map[string]any
	if out := run(0, "--json", "doctor", "rescue"); json.Unmarshal([]byte(out), &report) != nil || report["eroot"] != target || report["vdb_path"] != db {
		t.Error(out)
	}
	write(filepath.Join(db, "cat/driver-1/NEEDED.ELF.2"), "X86_64;/opt/dev kit-other/bin/example;;;;x86_64\n")
	if out := run(1, "doctor", "linkage"); !strings.Contains(out, "outside EPREFIX") {
		t.Error(out)
	}
	write(filepath.Join(target, "var/cache/edb/mtimedb"), `{"resume":{"mergelist":[["ebuild","/","cat/driver-1","merge"]]}}`)
	if err := os.Rename(db, db+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", db); err != nil {
		t.Fatal(err)
	}
	if out := run(1, "--json", "doctor", "rescue"); !strings.Contains(out, `"area":"vdb"`) || !strings.Contains(out, `"area":"portage"`) || !strings.Contains(out, `"dependencies_checked":false`) {
		t.Error(out)
	}
}

func TestDetachedRootRedirectedVDB(t *testing.T) {
	for _, prefix := range []string{"", "/opt/gentoo"} {
		t.Run("prefix="+prefix, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, prefix)
			if err := os.MkdirAll(target, 0755); err != nil {
				t.Fatal(err)
			}
			outside := t.TempDir()
			record := filepath.Join(outside, "db/pkg/cat/decoy-1")
			if err := os.MkdirAll(record, 0755); err != nil {
				t.Fatal(err)
			}
			for key, value := range map[string]string{"SLOT": "0", "EAPI": "8", "repository": "gentoo", "CONTENTS": "dir /usr\n"} {
				if err := os.WriteFile(filepath.Join(record, key), []byte(value), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(outside, filepath.Join(target, "var")); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"doctor", "vdb"}, {"doctor", "linkage"}, {"installed", "--best", "cat/decoy"}, {"sets", "@installed"}, {"--json", "doctor", "rescue"}} {
				cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^TestPrefixProcess$", "--"}, args...)...)
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "ROOT=" + root, "EPREFIX=" + prefix, "NO_COLOR=1", "ARISE_TEST_PREFIX_PROCESS=1"}
				b, err := cmd.CombinedOutput()
				if err == nil || strings.Contains(string(b), "decoy-1") || !strings.Contains(string(b), "installed database") {
					t.Errorf("%v: %s %v", args, b, err)
				}
			}
		})
	}
}
