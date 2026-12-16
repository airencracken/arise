package phaseproto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

// Deliberately mix profile and package EAPIs. The package chooses which
// variables reach children of the shell that sources the ebuild.
func profilePhaseRequest(t *testing.T, eapi, body string) Request {
	t.Helper()
	return configuredPhaseRequest(t, eapi, body, "", nil)
}

func configuredPhaseRequest(t *testing.T, eapi, body, defaults string, env map[string]string) Request {
	t.Helper()
	level := map[string]string{"7": "9", "8": "7", "9": "8"}[eapi]
	root := t.TempDir()
	config := filepath.Join(root, "etc/portage")
	repo := filepath.Join(root, "repo")
	for file, data := range map[string]string{
		"etc/portage/repos.conf":    "[test]\nlocation = " + repo + "\n",
		"etc/portage/package.env":   "app-misc/state-probe lifecycle\n",
		"etc/portage/env/lifecycle": "PROBE_PACKAGE_ENV=yes\nREPLACING_VERSIONS=\"29 30\"\n",
		"repo/profiles/repo_name":   "test\n",
		"repo/profiles/base/eapi":   level + "\n",
		"repo/profiles/leaf/eapi":   level + "\n",
		"repo/profiles/leaf/parent": "../base\n",
		"repo/profiles/base/make.defaults": `ARCH="amd64"
CONFIG_PROTECT="/etc"
CONFIG_PROTECT_MASK="/etc/skip"
PROFILE_ONLY_VARIABLES="ARCH"
USE_EXPAND="PROBE_CPU"
USE_EXPAND_UNPREFIXED="ARCH PROBE_PLATFORM"
USE_EXPAND_HIDDEN="PROBE_CPU"
USE_EXPAND_IMPLICIT="ARCH PROBE_CPU PROBE_PLATFORM"
USE_EXPAND_VALUES_ARCH="amd64 arm64"
USE_EXPAND_VALUES_PROBE_CPU="alpha beta gamma"
USE_EXPAND_VALUES_PROBE_PLATFORM="unix other"
USE_EXPAND_VALUES_ORDINARY="unrelated"
IUSE_IMPLICIT="special"
PROBE_CPU="alpha beta"
PROBE_PLATFORM="unix other"
ENV_UNSET="PROBE_REMOVE PROBE_KEEP"
PROBE_REMOVE="drop this"
PROBE_KEEP="keep this"
ac_cv_probe="parent value"
`,
		"repo/profiles/leaf/make.defaults": `ENV_UNSET="-PROBE_KEEP"
ac_cv_probe="$ac_cv_probe with spaces"
` + defaults,
	} {
		path := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(repo, "profiles/leaf"), filepath.Join(config, "make.profile")); err != nil {
		t.Fatal(err)
	}
	cfg, err := portage.LoadEffectiveConfigWithEnvironment(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	request := phaseStateRequestForEAPI(t, eapi, body)
	request.ID, request.Command, request.Phase = "profile", "run_phase", "pkg_setup"
	request.Env = map[string]string{"IUSE_EFFECTIVE": "bogus", "IUSE_REFERENCEABLE": "bogus", "USE": "amd64 probe_cpu_beta unix special PROBE_CPU_extra", "PROBE_REMOVE": "request", "GZIP": "unsafe", "A": "probe.tar"}
	for name, value := range env {
		request.Env[name] = value
	}
	request, err = ApplyPackagePolicy(request, PackagePolicy{
		Configuration: cfg, ConfigRoot: config, Repositories: []portage.RepoEntry{{Name: "test", Location: repo}}, Repository: "test",
		CPV: "app-misc/state-probe-1", Slot: "0", WorkDir: request.WorkDir, BuildDir: request.BuildDir, TempDir: request.TempDir, HomeDir: filepath.Join(root, "home"), ImageDir: request.ImageDir, SourceDir: request.SourceDir,
		Use: map[string]bool{"amd64": true, "probe_cpu_beta": true, "PROBE_CPU_extra": true, "unix": true, "special": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	request.ID, request.Command, request.Phase = "", "", ""
	return request
}

func TestPMSProfilePhaseEnvironment(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		for _, mode := range []string{"batch", "split"} {
			t.Run(eapi+"/"+mode, func(t *testing.T) {
				request := profilePhaseRequest(t, eapi, `
IUSE="PROBE_CPU_extra"
check_profile() {
	local name
	for name in PROBE_CPU PROBE_PLATFORM USE_EXPAND_VALUES_PROBE_CPU USE_EXPAND_VALUES_PROBE_PLATFORM USE_EXPAND_VALUES_ARCH ENV_UNSET IUSE_IMPLICIT ARCH CONFIG_PROTECT CONFIG_PROTECT_MASK USE_EXPAND USE_EXPAND_HIDDEN USE_EXPAND_UNPREFIXED USE_EXPAND_IMPLICIT; do
		[[ -v $name ]] || die "missing $name at $EBUILD_PHASE"
		if [[ $EAPI == 9 ]]; then
			[[ ${!name@a} != *x* ]] || die "exported $name at $EBUILD_PHASE"
		else
			[[ $(declare -p "$name") =~ ^declare\ -[^[:space:]]*x ]] || die "unexported $name at $EBUILD_PHASE"
		fi
	done
	[[ $PROBE_CPU == beta && $PROBE_PLATFORM == unix && $USE_EXPAND_VALUES_PROBE_CPU == "alpha beta gamma" ]] || die "wrong profile projection"
	[[ $ENV_UNSET == PROBE_REMOVE && ! -v PROBE_REMOVE && ! -v GZIP && ! -v IUSE_REFERENCEABLE && ! -v IUSE_EFFECTIVE ]] || die "unset policy"
	[[ $ac_cv_probe == "parent value with spaces" && $PROBE_KEEP == "keep this" ]] || die "missing defaults"
	[[ $PROFILE_ONLY_VARIABLES == ARCH && $USE_EXPAND_VALUES_ORDINARY == unrelated ]] || die "missing ordinary variable"
	for name in PROFILE_ONLY_VARIABLES ac_cv_probe PROBE_KEEP USE_EXPAND_VALUES_ORDINARY HOME TMPDIR SYSROOT ESYSROOT BROOT; do
		[[ $(declare -p "$name") =~ ^declare\ -[^[:space:]]*x ]] || die "not exported $name"
	done
}
check_profile
pkg_setup() { check_profile; in_iuse probe_cpu_alpha && use probe_cpu_beta || die 'bad IUSE'; }
src_unpack() { mkdir -p "$S" || die; check_profile; }
src_prepare() {
	check_profile
	[[ $(printenv ac_cv_probe) == "parent value with spaces" ]] || die "ordinary child variable"
	if [[ $EAPI == 9 ]]; then
		! printenv PROBE_CPU >/dev/null || die "visible to child"
	else
		[[ $(printenv PROBE_CPU) == beta ]] || die "missing in child"
	fi
}
pkg_nofetch() { check_profile; }
pkg_pretend() { check_profile; }
src_configure() { check_profile; }
src_compile() { check_profile; }
src_test() { check_profile; }
src_install() { check_profile; }
pkg_preinst() { check_profile; }
pkg_postinst() { check_profile; }
pkg_config() { check_profile; }
pkg_info() { check_profile; }
`)
				for _, phase := range []string{"pkg_pretend", "pkg_nofetch"} {
					runPhaseStateSequence(t, request, mode == "split", phase)
				}
				runPhaseStateSequence(t, request, mode == "split", "pkg_setup", "src_unpack", "src_prepare", "src_configure", "src_compile", "src_test", "src_install", "pkg_preinst", "pkg_postinst", "pkg_config", "pkg_info")
			})
		}
	}
}

func TestPMSProfileRestoredEnvironment(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			request := profilePhaseRequest(t, eapi, "pkg_prerm() { die 'sourced ebuild instead of stored state'; }")
			request.Environment = filepath.Join(request.TempDir, "installed")
			// Simulate the saved state of a package built by a worker which
			// exported profile controls unconditionally. The ebuild's own exports
			// must survive, even if the current profile filters that name at startup.
			state := "EAPI=" + eapi + "\n" + `export PROBE_REMOVE=from_build
INHERITED="saved-eclass old-helper"
export PROBE_CPU=beta USE_EXPAND=PROBE_CPU USE_EXPAND_VALUES_PROBE_CPU="alpha beta gamma"
export IUSE_REFERENCEABLE=bogus IUSE_EFFECTIVE=bogus
verify_saved() {
	[[ $INHERITED == "saved-eclass old-helper" ]] || die "lost saved eclasses"
	[[ ! -v IUSE_EFFECTIVE && ! -v IUSE_REFERENCEABLE ]] || die "conceptual IUSE leaked from snapshot"
	[[ $PROBE_REMOVE == from_build && $(printenv PROBE_REMOVE) == from_build ]] || die "lost build export"
	[[ $PROBE_CPU == beta && $USE_EXPAND_VALUES_PROBE_CPU == "alpha beta gamma" ]] || die "missing profile values"
	if [[ $EAPI == 9 ]]; then
		[[ ${PROBE_CPU@a} != *x* && ${USE_EXPAND@a} != *x* && ${USE_EXPAND_VALUES_PROBE_CPU@a} != *x* ]] || die 'stale export'
	else
		local name
		for name in PROBE_CPU USE_EXPAND USE_EXPAND_VALUES_PROBE_CPU; do
			[[ $(declare -p "$name") =~ ^declare\ -[^[:space:]]*x ]] || die "lost export $name"
		done
	fi
}
pkg_prerm() { verify_saved; export PHASE_RESULT=prerm; }
pkg_postrm() { verify_saved; [[ $PHASE_RESULT == prerm ]] || die 'missing state'; }
`
			if err := os.WriteFile(request.Environment, []byte(state), 0600); err != nil {
				t.Fatal(err)
			}
			request.EmitMetadata = true
			runPhaseStateSequence(t, request, true, "pkg_prerm", "pkg_postrm")
		})
	}
}

func TestPMSMagicEclassVariables(t *testing.T) {
	for _, level := range []string{"7", "8", "9"} {
		t.Run(level, func(t *testing.T) {
			request := phaseStateRequestForEAPI(t, level, `
[[ ! -v ECLASS ]] || die 'ECLASS before inherit'
inherit outer second
[[ ! -v ECLASS ]] || die 'ECLASS retained'
check_magic() {
	[[ ! -v ECLASS ]] || die 'current eclass outside inherit'
	local name
	for name in outer nested second; do
		[[ " $INHERITED " == *" $name "* ]] || die "missing $name in INHERITED"
	done
	if [[ $EAPI == 9 ]]; then
		[[ ${INHERITED@a} != *x* ]] || die 'INHERITED exported'
	fi
	if [[ -v DEFINED_PHASES ]]; then
		[[ " $DEFINED_PHASES " == *" prepare "* && " $DEFINED_PHASES " == *" unpack "* ]] || die "invalid DEFINED_PHASES: $DEFINED_PHASES"
	fi
}
check_magic
src_unpack() { check_magic; mkdir -p "$S" || die; }
src_prepare() { check_magic; outer_src_prepare; [[ $PREPARED == yes ]] || die "lost eclass function"; }
src_compile() { [[ $CONFIGURED == second ]] || die "wrong phase alias"; }
`)
			dir := t.TempDir()
			request.EclassDirs = []string{dir}
			for name, body := range map[string]string{
				"nested": `[[ $ECLASS == nested ]] || die 'bad nested eclass'`,
				"outer": `[[ $ECLASS == outer ]] || die 'bad outer eclass'
inherit nested
[[ $ECLASS == outer ]] || die 'lost outer eclass'
outer_src_prepare() { PREPARED=yes; }
outer_src_configure() { die 'overridden alias'; }
EXPORT_FUNCTIONS src_prepare src_configure`,
				"second": `[[ $ECLASS == second ]] || die 'bad second eclass'
second_src_configure() { CONFIGURED=second; }
EXPORT_FUNCTIONS src_configure`,
			} {
				if err := os.WriteFile(filepath.Join(dir, name+".eclass"), []byte(body+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			runPhaseStateSequence(t, request, true, "src_unpack", "src_prepare", "src_configure", "src_compile")
		})
	}
}

func TestPMSInvalidProfileGroup(t *testing.T) {
	// A profile control is a list of names, never a shell subscript.
	for _, key := range []string{"USE_EXPAND", "USE_EXPAND_IMPLICIT", "USE_EXPAND_UNPREFIXED"} {
		t.Run(key, func(t *testing.T) {
			runPMSWorker(t, "9", key+"='bad[index]'\nsrc_compile() { die 'ran phase'; }", "invalid USE_EXPAND group")
		})
	}
}

func TestPMSLifecycleEnvironment(t *testing.T) {
	// PMS 11.1 and 11.1.2. An unmerge must see a defined empty
	// value. For a slot move the incoming list and outgoing version differ.
	const hooks = `
check_transaction() {
	local name=$1 expected=$2
	[[ $PROBE_PACKAGE_ENV == yes ]] || die "missing ordinary package.env variable"
	if printenv ___ARISE_MERGE_TYPE ___ARISE_REPLACING ___ARISE_REPLACED_BY | grep -q .; then
		die "transaction internals exported"
	fi
	[[ -v $name && ${!name} == "$expected" ]] || die "wrong $name: ${!name}"
	if [[ $EAPI == 9 ]]; then
		! printenv "$name" >/dev/null || die "exported $name"
	else
		printenv "$name" >/dev/null && [[ $(printenv "$name") == "$expected" ]] || die "missing child value $name"
	fi
}
pkg_setup() { check_transaction MERGE_TYPE "$want_type"; }
pkg_preinst() { check_transaction REPLACING_VERSIONS "$want_list"; }
pkg_postinst() { check_transaction REPLACING_VERSIONS "$want_list"; }
pkg_prerm() { check_transaction REPLACED_BY_VERSION "$want_new"; }
pkg_postrm() { check_transaction REPLACED_BY_VERSION "$want_new"; }
`
	const stale = `MERGE_TYPE=buildonly
REPLACING_VERSIONS="17 18"
REPLACED_BY_VERSION="19 20"
`
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range []struct {
			name, merge, list, newVersion string
			removal                       bool
		}{
			{"source", "source", "", "", false},
			{"binary", "binary", "2-r1 3", "", false},
			{"buildonly", "buildonly", "", "", false},
			{"unmerge", "source", "", "", true},
			{"replaced", "source", "", "2-r1", true},
		} {
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				env := map[string]string{"want_type": tc.merge, "want_list": tc.list, "want_new": tc.newVersion}
				defaults := stale
				if tc.merge != "source" || tc.newVersion != "" {
					defaults += `ENV_UNSET="MERGE_TYPE REPLACING_VERSIONS REPLACED_BY_VERSION"` + "\n"
					env["MERGE_TYPE"] = tc.merge
					env["REPLACING_VERSIONS"] = tc.list
					env["REPLACED_BY_VERSION"] = tc.newVersion
				}
				r := configuredPhaseRequest(t, api, hooks, defaults, env)
				if tc.removal || tc.merge == "binary" {
					r.Environment = filepath.Join(r.TempDir, "installed")
					writeBuildFile(t, r.Environment, "EAPI="+api+"\n"+stale+hooks, 0600)
				}
				switch {
				case tc.removal:
					runPhaseStateSequence(t, r, true, "pkg_prerm", "pkg_postrm")
				case tc.merge == "buildonly":
					runPhaseStateSequence(t, r, false, "pkg_setup")
				default:
					runPhaseStateSequence(t, r, true, "pkg_setup", "pkg_preinst", "pkg_postinst")
				}
			})
		}
	}
}

func TestRejectInvalidLifecycleRequest(t *testing.T) {
	for _, tc := range [][2]string{
		{"MERGE_TYPE", "profile"},
		{"REPLACED_BY_VERSION", "1 2"},
		{"REPLACED_BY_VERSION", "1*"},
		{"REPLACING_VERSIONS", "1 2 "},
		{"REPLACING_VERSIONS", " 1"},
		{"REPLACING_VERSIONS", "1 >=2"},
	} {
		r := phaseStateRequest(t, "")
		r.ID, r.Command, r.Phase = "invalid", "run_phase", "pkg_preinst"
		r.Env = map[string]string{tc[0]: tc[1]}
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), tc[0]) {
			t.Errorf("%s=%q: %v", tc[0], tc[1], err)
		}
	}
}
