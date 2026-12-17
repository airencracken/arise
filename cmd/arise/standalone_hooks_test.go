package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/dsnet/compress/bzip2"
)

func TestRemovalCLIProcess(t *testing.T) {
	if os.Getenv("ARISE_TEST_PREFIX_PROCESS") != "1" {
		return
	}
	builtInPrefix = os.Getenv("ARISE_TEST_HOST_PREFIX")
	TestPrefixProcess(t)
}

func removalEnvironment(t *testing.T, path, state string) {
	t.Helper()
	var buf bytes.Buffer
	w, err := bzip2.NewWriter(&buf, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte(state)); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, buf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestPMSStandaloneHooks(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, kind := range []string{"arise", "portage", "prefix"} {
			t.Run(api+"/"+kind, func(t *testing.T) {
				t.Parallel()
				checkStandaloneHooks(t, api, kind)
			})
		}
	}
}

func removalFixture(t *testing.T, base, root, host, prefix string) (rebuild.RebuildConfig, func(string, string), func(...string) (string, error)) {
	t.Helper()
	eroot := filepath.Join(root, prefix)
	vdb, repo, db := filepath.Join(eroot, "var/db/pkg"), filepath.Join(eroot, "var/db/repos/gentoo"), filepath.Join(base, "db")
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{vdb, filepath.Join(host, "var/db/pkg"), filepath.Join(eroot, "var/tmp"), filepath.Join(eroot, "var/cache/distfiles"), filepath.Join(repo, "eclass")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(repo, "profiles/repo_name"), "gentoo\n")
	write(filepath.Join(repo, "metadata/layout.conf"), "masters =\n")
	write(filepath.Join(eroot, "var/lib/portage/world"), "")
	write(filepath.Join(eroot, "etc/portage/make.conf"), "ARCH=amd64\nFEATURES=\"-userpriv -network-sandbox\"\n")
	handle, err := ingest.OpenDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err = handle.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := rebuild.RebuildConfig{
		RepoDir: repo, Repository: "gentoo", Repositories: []portage.RepoEntry{{Name: "gentoo", Location: repo}},
		RootDir: root, BrootDir: host, EPrefix: prefix, VdbDir: vdb, WorkDirBase: filepath.Join(eroot, "var/tmp"),
		DistfilesDir: filepath.Join(eroot, "var/cache/distfiles"), PhaseProtocol: true, PhaseLogDir: filepath.Join(base, "logs"), JournalDir: filepath.Join(base, "journal"),
	}
	run := func(args ...string) (string, error) {
		t.Helper()
		flags := []string{"-test.run=^TestRemovalCLIProcess$", "--", "--db", db, "--repo", repo}
		binary, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), binary, append(flags, args...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + base, "ROOT=" + root, "EPREFIX=" + prefix, "ARISE_TEST_HOST_PREFIX=" + host, "ARISE_TEST_PREFIX_PROCESS=1", "NO_COLOR=1", "XDG_CACHE_HOME=" + filepath.Join(base, "cache")}
		out, err := cmd.CombinedOutput()
		return string(out), err

	}
	return cfg, write, run
}

func checkStandaloneHooks(t *testing.T, api, kind string) {
	t.Helper()
	base := t.TempDir()
	root, host := filepath.Join(base, "root"), filepath.Join(base, "host")
	prefix := ""
	if kind == "prefix" {
		prefix = "/opt/test prefix"
	}
	eroot := filepath.Join(root, prefix)
	cfg, write, run := removalFixture(t, base, root, host, prefix)
	repo := cfg.RepoDir
	record := filepath.Join(cfg.VdbDir, "app-misc/probe-1")
	write(filepath.Join(eroot, "want-uid"), strconv.Itoa(os.Geteuid())+"\n")
	// Carry one protected file through all six privileged phases. UID 0
	// must retain DAC override in the guest. A user build keeps its own UID.
	secret := filepath.Join(root, "private", "probe")
	write(secret, "locked\n")
	if os.Geteuid() == 0 {
		if err := os.Chmod(secret, 0000); err != nil {
			t.Fatal(err)
		}
	}
	const access = `
check_access() {
 local expected value
 read -r expected < "$EROOT/want-uid" && [[ $EUID == "$expected" ]] || die "wrong uid at $1"
 read -r value < "$ROOT/private/probe" && [[ $value == "$1" ]] || die "lost ROOT access at $1"
 echo "$2" > "$ROOT/private/probe" || die
}
`
	const hooks = access + `
pkg_prerm ()
{
 check_access configured handed-off
 [[ $SAVED == built && -f $EROOT/usr/share/probe/file ]] || die "missing build state or payload"
 [[ ! -e $BROOT/usr/bin/host-install-tool ]] || die "unexpected installer"
 echo "pre $PF" >> "$EROOT/trace" || die
 HANDOFF=ready
}
pkg_postrm ()
{
 check_access handed-off done
 [[ $HANDOFF == ready && ! -e $EROOT/usr/share/probe/file ]] || die "wrong removal order"
 echo "post $PF" >> "$EROOT/trace" || die
}
`
	body := "EAPI=" + api + "\nSLOT=0\nKEYWORDS=amd64\nS=$WORKDIR\n"
	if api != "7" {
		write(filepath.Join(host, "var/db/pkg/app-misc/host-install-tool-1/SLOT"), "0\n")
		write(filepath.Join(host, "usr/bin/host-install-tool"), "installed\n")
		body += `IDEPEND=app-misc/host-install-tool
`
	}
	body += `
pkg_setup() {
 check_access locked setup
 echo 'probe:x:40001:' > "$ROOT/private/group" || die
}
src_install() {
 echo payload > file || die
 insinto /usr/share/probe
 doins file
}
pkg_preinst() {
 check_access setup preinstalled
 if [[ $EAPI != 7 ]]; then
  [[ -f $BROOT/usr/bin/host-install-tool ]] || die "missing installer"
 fi
 local staged=$ED/usr/share/probe/file value
 if [[ $EUID == 0 ]]; then chmod 000 "$staged" || die; fi
 read -r value < "$staged" && [[ $value == payload ]] || die "lost image access"
 echo checked > "$staged" || die
 chmod 644 "$staged" || die
}
pkg_postinst() {
 check_access preinstalled installed
 SAVED=built
}
pkg_config() {
 [[ $SAVED == built ]] || die "missing post-install state"
 check_access installed configured
 SAVED=changed
}
` + hooks
	write(filepath.Join(repo, "app-misc/probe/probe-1.ebuild"), body)
	if err := rebuild.RebuildPackage(t.Context(), "app-misc/probe-1", &cfg); err != nil {
		t.Fatal(err)
	}
	life, err := rebuild.OpenInstalledLifecycle(record, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	runErr := life.Run(t.Context(), "pkg_config")
	if err := life.Close(); err != nil || runErr != nil {
		t.Fatalf("pkg_config: %v close: %v", runErr, err)
	}
	if api != "7" {
		for _, path := range []string{"var/db/pkg/app-misc/host-install-tool-1", "usr/bin/host-install-tool"} {
			if err := os.Rename(filepath.Join(host, path), filepath.Join(base, filepath.Base(path))); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Re-sourcing either recipe would run the wrong code.
	write(filepath.Join(record, "probe-1.ebuild"), "EAPI="+api+"\nSLOT=0\ndie 'sourced stored recipe'\n"+hooks)
	write(filepath.Join(repo, "app-misc/probe/probe-1.ebuild"), "EAPI="+api+"\ndie 'sourced current recipe'\n")
	if kind == "portage" {
		if err := os.Rename(filepath.Join(record, "ARISE_PHASE_ENV_ABI"), filepath.Join(base, "abi")); err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(record, "DEFINED_PHASES"), "prerm postrm\n")
		removalEnvironment(t, filepath.Join(record, "environment.bz2"), "declare -x EAPI=\""+api+"\"\n"+`declare -x CATEGORY="app-misc"
declare -x PF="probe-1"
declare -- SAVED="built"
`+hooks)
	}
	if kind == "prefix" && api == "8" {
		for _, tc := range []struct{ field, value string }{
			{"EPREFIX", "/somewhere-else\n"},
			{"CONTENTS", "obj /outside 00000000000000000000000000000000 1\n"},
		} {
			path := filepath.Join(record, tc.field)
			good, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			write(path, tc.value)
			if out, err := run("--pretend", "uninstall", "app-misc/probe"); err == nil || !strings.Contains(out, "EPREFIX") {
				t.Fatalf("unsafe %s accepted: %v %s", tc.field, err, out)
			}
			write(path, string(good))
		}
	}
	out, err := run("--pretend", "--json", "uninstall", "app-misc/probe")
	var plan jsonPlan
	if err != nil || json.Unmarshal([]byte(out), &plan) != nil || len(plan.PlanSHA256) != 64 || len(plan.Uninstall) != 1 {
		t.Fatalf("preview: %v %s", err, out)
	}
	trace := filepath.Join(eroot, "trace")
	if kind == "portage" && api == "9" {
		path := filepath.Join(record, "environment.bz2")
		good, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		removalEnvironment(t, path, `declare -x EAPI="9"
declare -x CATEGORY="app-misc"
declare -x PF="probe-1"
declare -- SAVED="built"
CHANGED=yes
`+hooks)
		if out, err := run("--approve-plan-sha256", plan.PlanSHA256, "uninstall", "app-misc/probe"); err == nil || !strings.Contains(out, "plan") {
			t.Fatalf("accepted modified snapshot: %v %s", err, out)
		}
		write(path, string(good))
	}
	if _, err := os.Stat(trace); !os.IsNotExist(err) {
		t.Fatal("preview executed hook")
	}
	out, err = run("--approve-plan-sha256", plan.PlanSHA256, "uninstall", "app-misc/probe")
	if err != nil {
		t.Fatalf("uninstall: %v %s", err, out)
	}
	data, err := os.ReadFile(trace)
	if err != nil || string(data) != "pre probe-1\npost probe-1\n" {
		t.Fatalf("trace %q: %v %s", data, err, out)
	}
	{
		data, err := os.ReadFile(secret)
		if err != nil || string(data) != "done\n" {
			t.Fatalf("root access: %q %v", data, err)
		}
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) || !strings.Contains(out, "Published complete pre-removal recovery set") {
		t.Fatalf("removal: %v %s", err, out)
	}
}

func TestSavedRemovalConsistency(t *testing.T) {
	const identity = "declare -x CATEGORY=\"app-misc\"\ndeclare -x PF=\"probe-1\"\ndeclare -x EAPI=\"8\"\n"
	const hook = "pkg_postrm () \n{ \n    :\n}\n"
	const good = identity + hook
	for _, tc := range []struct{ name, snapshot, phases, abi string }{
		{"changed", good, "postrm", ""},
		{"wrong-package", strings.Replace(good, "probe-1", "probe-2", 1), "postrm", ""},
		{"wrong-category", strings.Replace(good, "app-misc", "app-other", 1), "postrm", ""},
		{"wrong-api", strings.Replace(good, "8", "9", 1), "postrm", ""},
		{"missing-identity", hook, "postrm", ""},
		{"missing-function", identity, "postrm", ""},
		{"duplicate-function", good + hook, "postrm", ""},
		{"undeclared", good, "-", ""},
		{"duplicate", good, "postrm pkg_postrm", ""},
		{"extra", good + "pkg_prerm ()\n{\n    :\n}\n", "postrm", ""},
		{"legacy", good, "postrm", "1"},
		{"framed", phaseproto.SavedEnvironmentMarker + "\n" + phaseproto.SavedLifecyclePrefix + " pkg_prerm\n" + good, "postrm", portage.PhaseEnvironmentABI},
		{"binary", good + "\x00", "postrm", ""},
		{"redirected", good, "postrm", ""},
		{"fifo", good, "postrm", ""},
		{"corrupt", good, "postrm", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			dir := filepath.Join(base, "app-misc/probe-1")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			for name, text := range map[string]string{"CONTENTS": "", "probe-1.ebuild": "EAPI=8\npkg_postrm() { :; }\n", "EAPI": "8\n", "DEFINED_PHASES": tc.phases + "\n", "ARISE_PHASE_ENV_ABI": tc.abi} {
				if name == "ARISE_PHASE_ENV_ABI" && text == "" {
					continue
				}
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(dir, "environment.bz2")
			switch tc.name {
			case "fifo":
				if err := syscall.Mkfifo(path, 0600); err != nil {
					t.Fatal(err)
				}
			case "redirected":
				other := filepath.Join(base, "other")
				removalEnvironment(t, other, tc.snapshot)
				if err := os.Symlink(other, path); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				if err := os.WriteFile(path, []byte(good), 0644); err != nil {
					t.Fatal(err)
				}
			default:
				removalEnvironment(t, path, tc.snapshot)
			}
			plan, err := inspectUninstallVDB(dir)
			if tc.name == "changed" {
				if err != nil || plan == nil {
					t.Fatalf("valid snapshot: %v", err)
				}
				removalEnvironment(t, path, tc.snapshot+"CHANGED=yes\n")
				if _, err := plan.Open(nil); err == nil || !strings.Contains(err.Error(), "changed after preview") {
					t.Fatalf("stale removal: %v", err)
				}
			} else if err == nil {
				t.Fatal("accepted invalid installed state")
			}
		})
	}
}

// A move renames the installed record and recipe. It must not rewrite
// historical shell code or let an unrelated record supply removal hooks.
func TestMovedSavedRemoval(t *testing.T) {
	const chain = "move app-misc/original app-test/bridge\nmove app-test/bridge app-test/renamed\n"
	for _, mode := range []string{"chain", "category", "name", "missing", "foreign", "revision", "api", "partial", "conflicting", "wrong-record", "changed"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			repo := filepath.Join(root, "repo")
			config := filepath.Join(root, "etc/portage")
			oldRepo, oldConfig := *repoPath, *portageConfigRoot
			*repoPath, *portageConfigRoot = repo, config
			t.Cleanup(func() { *repoPath, *portageConfigRoot = oldRepo, oldConfig })
			write := func(path, text string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			dir := filepath.Join(root, "var/db/pkg/app-test/renamed-1-r2")
			write(filepath.Join(config, "repos.conf"), "[DEFAULT]\nmain-repo = local\n[local]\nlocation = "+repo+"\n")
			write(filepath.Join(repo, "profiles/repo_name"), "local\n")
			rules := filepath.Join(repo, "profiles/updates/1Q-2026")
			write(rules, chain)
			category, pf, api := "app-misc", "original-1-r2", "8"
			repository, record := "local", "renamed-1-r2"
			var extra string
			switch mode {
			case "category":
				pf = "renamed-1-r2"
				write(rules, "move app-misc/renamed app-test/renamed\n")
			case "name":
				category = "app-test"
				write(rules, "move app-test/original app-test/renamed\n")
			case "missing":
				write(rules, "")
			case "foreign":
				repository = "another"
			case "revision":
				pf = "original-1-r1"
			case "api":
				api = "7"
			case "partial":
				write(rules, "move app-misc/original app-test/bridge\n")
			case "conflicting":
				extra = "export PF=other-1-r2\n"
			case "wrong-record":
				record = "other-1-r2"
			}
			for name, value := range map[string]string{"CATEGORY": "app-test", "PF": record, "repository": repository, "EAPI": "8", "SLOT": "0", "CONTENTS": "", "DEFINED_PHASES": "postrm", "renamed-1-r2.ebuild": "EAPI=8\npkg_postrm() { echo removed; }"} {
				write(filepath.Join(dir, name), value+"\n")
			}
			state := extra + "declare -x CATEGORY=\"" + category + "\"\nexport PF='" + pf + "'\ndeclare -- EAPI=\"" + api + "\"\npkg_postrm ()\n{\n    echo removed\n}\n"
			removalEnvironment(t, filepath.Join(dir, "environment.bz2"), state)
			plan, err := inspectUninstallVDB(dir)
			switch mode {
			case "chain", "category", "name", "changed":
				if err != nil || plan == nil {
					t.Fatalf("valid move refused: %v", err)
				}
				if mode == "changed" {
					write(rules, "")
					if _, err := plan.Open(nil); err == nil || !strings.Contains(err.Error(), "move") {
						t.Fatalf("lost proof after preview: %v", err)
					}
				}
			default:
				if err == nil {
					t.Fatal("accepted mismatched snapshot")
				}
			}
		})
	}
}

func TestPkgcoreRemoval(t *testing.T) {
	for _, mode := range []string{"implicit", "moved", "unmarked", "partial", "empty", "wrong-api", "contradiction", "marker-drift"} {
		t.Run(mode, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "app-test", "probe-1")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			write := func(key, text string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, key), []byte(text+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			for key, value := range map[string]string{"EAPI": "9", "SLOT": "0", "repository": "gentoo", "CONTENTS": "", "DEFINED_PHASES": "postrm", "probe-1.ebuild": "EAPI=9\npkg_postrm() { echo removed; }"} {
				write(key, value)
			}
			if mode != "unmarked" {
				write("PKGMANAGER", "pkgcore 0.12.51")
			}
			shell := "declare -x EAPI=\"9\"\n"
			switch mode {
			case "moved":
				write("CATEGORY", "app-test")
				write("PF", "probe-1")
			case "partial":
				shell += "declare -x PF=probe-1\n"
			case "empty":
				shell += "export PF=''\nexport CATEGORY=''\n"
			case "wrong-api":
				shell = "declare -x EAPI=8\n"
			case "contradiction":
				write("CATEGORY", "app-test")
				write("PF", "probe-2")
			}
			removalEnvironment(t, filepath.Join(dir, "environment.bz2"), shell+"pkg_postrm ()\n{\n    echo removed\n}\n")
			plan, err := inspectUninstallVDB(dir)
			switch mode {
			case "implicit", "moved", "marker-drift":
				if err != nil || plan == nil {
					t.Fatalf("pkgcore removal: %v", err)
				}
				if mode == "marker-drift" {
					write("PKGMANAGER", "other 1.2")
					if _, err := plan.Open(nil); err == nil || !strings.Contains(err.Error(), "pkgcore") {
						t.Fatalf("lost identity proof: %v", err)
					}
				}
			default:
				if err == nil {
					t.Fatal("invalid pkgcore record accepted")
				}
			}
		})
	}
}
