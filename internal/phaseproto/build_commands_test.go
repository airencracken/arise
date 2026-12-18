package phaseproto

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
	"github.com/airencracken/arise/internal/portage"
)

// Each configure invocation writes its actual argv, including empty arguments.
// The help probe must use the same ECONF_SOURCE as the final invocation.
func buildCommandRequest(t *testing.T, api, body, help string) Request {
	t.Helper()
	r := phaseStateRequestForEAPI(t, api, body)
	r.Env = map[string]string{"CHOST": "target-host", "ECONF_SOURCE": "./configure scripts"}
	dir := filepath.Join(r.SourceDir, "configure scripts")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	writeBuildFile(t, filepath.Join(dir, "configure"), `#!/bin/sh
if [ "$1" = --help ]; then
	[ "$#" = 1 ] || exit 20
	[ "$FAIL_HELP" != yes ] || exit 21
	cat help
	exit $?
fi
[ "$FAIL_RUN" != yes ] || exit 22
printf '%s\0' "$@" > arguments
`, 0755)
	writeBuildFile(t, filepath.Join(r.SourceDir, "help"), help, 0644)
	return r
}

func buildCommandArgs(t *testing.T, r Request, file string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(r.SourceDir, file))
	if err != nil || len(raw) == 0 || raw[len(raw)-1] != 0 {
		t.Fatalf("missing or truncated %s: %q, %v", file, raw, err)
	}
	return strings.Split(string(raw[:len(raw)-1]), "\x00")
}

func TestPMSEconfLayout(t *testing.T) {
	const help = "--datarootdir --docdir --htmldir --with-sysroot=PATH --disable-dependency-tracking --disable-silent-rules --enable-static --enable-shared"
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"native", "prefix", "cross"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				r := buildCommandRequest(t, api, `src_configure() {
	[[ $(type -t econf) == function ]] || die "econf is not internal"
	econf --extra="two words" "" 'literal *'
}`, help)
				r.Env["ABI"], r.Env["LIBDIR_amd64"] = "amd64", "lib64"
				sysroot := "/"
				if mode != "native" {
					r.EPrefix = "/opt/offset"
					sysroot = "/opt/offset"
					r.Env["CBUILD"], r.Env["CTARGET"] = "build-host", "target-tuple"
				}
				if mode == "cross" {
					r.RootDir, r.SysrootDir = "/target", "/sdk"
					sysroot = "/sdk"
					if api == "7" {
						sysroot += "/opt/offset"
					}
				}
				runPhaseStateSequence(t, r, false, "src_configure")
				p := r.EPrefix + "/usr"
				want := []string{"--prefix=" + p, "--datadir=" + p + "/share", "--mandir=" + p + "/share/man", "--infodir=" + p + "/share/info",
					"--sysconfdir=" + r.EPrefix + "/etc", "--localstatedir=" + r.EPrefix + "/var/lib", "--host=target-host", "--libdir=" + p + "/lib64",
					"--docdir=" + p + "/share/doc/state-probe-1", "--htmldir=" + p + "/share/doc/state-probe-1/html", "--with-sysroot=" + sysroot,
					"--disable-dependency-tracking", "--disable-silent-rules"}
				if api != "7" {
					want = append(want, "--datarootdir="+p+"/share", "--disable-static")
				}
				if mode != "native" {
					want = append(want, "--build=build-host", "--target=target-tuple")
				}
				args := buildCommandArgs(t, r, "arguments")
				if len(args) < 3 || !slices.Equal(args[len(args)-3:], []string{"--extra=two words", "", "literal *"}) {
					t.Fatalf("caller arguments %q", args)
				}
				got := args[:len(args)-3]
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("defaults %q, want %q", got, want)
				}
				if mode == "native" {
					for _, arg := range got {
						option, _, _ := strings.Cut(arg, "=")
						switch option {
						case "--disable-dependency-tracking", "--disable-silent-rules", "--with-sysroot", "--docdir", "--htmldir", "--datarootdir", "--disable-static":
							tabletest.Feature(t, api, option, "Yes")
						}
					}
				}
			})
		}
	}
}

func TestPMSEconfContext(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"case", "readonly", "abi", "no-help-options", "static", "fatal-help", "fatal-run"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				body, help, globals := "econf", "", ""
				switch mode {
				case "case":
					body = `shopt -s nocasematch
	econf --PREFIX=/ignored
	shopt -q nocasematch || die "lost shell option"`
					help = "--DOCDIR --DATAROOTDIR --HTMLDIR --WITH-SYSROOT --DISABLE-SILENT-RULES --DISABLE-DEPENDENCY-TRACKING --ENABLE-SHARED --ENABLE-STATIC"
				case "readonly":
					globals = "readonly source=application prefix=app argument=arg defaults=constant\n"
					body = "econf --prefix=/custom"
				case "abi":
					body = `ABI='' LIBDIR_=libempty econf --prefix=/custom`
				case "static":
					body = `econf
	mv arguments static || die
	printf '%s' '--enable-shared --enable-static-foo --enable-static_ --enable-static. --enable-static0 --enable-staticA --enable-staticz --enable-static+' > help || die
	econf`
					help = "--disable-static --enable-static"
				case "fatal-help":
					body = "FAIL_HELP=yes econf || :"
				case "fatal-run":
					body = "FAIL_RUN=yes econf || :"
				}
				r := buildCommandRequest(t, api, globals+"src_configure() {\n"+body+"\ntouch continued\n}", help)
				r.Env["ABI"], r.Env["LIBDIR_x86"] = "x86", "lib32"
				if strings.HasPrefix(mode, "fatal-") {
					r.ID, r.Command, r.Phase = "failed-configure", "run_phase", "src_configure"
					if events, err := runConstraintWorker(t, r); err == nil {
						t.Fatalf("ignored failure %+v", events)
					}
					for _, name := range []string{"continued", "arguments"} {
						if _, err := os.Stat(filepath.Join(r.SourceDir, name)); !os.IsNotExist(err) {
							t.Errorf("%s after failure: %v", name, err)
						}
					}
					return
				}
				runPhaseStateSequence(t, r, false, "src_configure")
				args := buildCommandArgs(t, r, "arguments")
				libdir := "/usr/lib32"
				if mode == "readonly" {
					libdir = "/custom/lib32"
				}
				if mode == "abi" {
					libdir = "/custom/libempty"
				}
				if !slices.Contains(args, "--libdir="+libdir) {
					t.Errorf("wrong ABI prefix %q", args)
				}
				for _, arg := range args {
					if strings.HasPrefix(arg, "--disable-") || strings.HasPrefix(arg, "--with-") || strings.HasPrefix(arg, "--docdir=") || strings.HasPrefix(arg, "--htmldir=") || strings.HasPrefix(arg, "--datarootdir=") {
						t.Errorf("unadvertised %s", arg)
					}
				}
				if mode == "static" && slices.Contains(buildCommandArgs(t, r, "static"), "--disable-static") {
					t.Error("disabled static without shared")
				}
			})
		}
	}
}

func TestPMSEmakeInvocation(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"program", "multiline", "override", "nonfatal", "extra", "empty-make"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				body := `emake 'VALUE=caller value' '' 'literal *'`
				if mode == "override" {
					body = `unset MAKE
	emake 'VALUE=caller value'`
				}
				if mode == "empty-make" {
					body = `MAKE='' nonfatal emake && die "empty program invoked default make"
	[[ ! -e result ]] || die "unexpected make output"`
				}
				if mode == "nonfatal" {
					body = `nonfatal emake fail
	[[ $? == 23 ]] || die "lost emake status"`
				}
				r := phaseStateRequestForEAPI(t, api, "src_compile() {\n"+body+"\n}")
				if err := os.Mkdir(r.SourceDir, 0755); err != nil {
					t.Fatal(err)
				}
				r.Env = map[string]string{"MAKE": "./make probe", "MAKEOPTS": "-s VALUE=user"}
				if mode == "extra" {
					r.Env["EXTRA_EMAKE"] = "TARGET=*\n*.c"
					writeBuildFile(t, filepath.Join(r.SourceDir, "probe.c"), "", 0644)
				}
				if mode == "multiline" {
					r.Env["MAKEOPTS"] = " \t-s\nVALUE=user\t"
				}
				writeBuildFile(t, filepath.Join(r.SourceDir, "make probe"), `#!/bin/sh
printf '%s\0' "$@" > arguments
[ "$3" != fail ] || exit 23
`, 0755)
				writeBuildFile(t, filepath.Join(r.SourceDir, "Makefile"), "all:\n\t@printf '%s' '$(VALUE)' > result\n", 0644)
				runPhaseStateSequence(t, r, false, "src_compile")
				if mode == "override" {
					checkBuildFile(t, filepath.Join(r.SourceDir, "result"), "caller value")
					return
				}
				if mode == "empty-make" {
					return
				}
				want := []string{"-s", "VALUE=user", "VALUE=caller value", "", "literal *"}
				if mode == "extra" {
					want = slices.Insert(want, 2, "TARGET=*", "*.c")
				}
				if mode == "nonfatal" {
					want = []string{"-s", "VALUE=user", "fail"}
				}
				if got := buildCommandArgs(t, r, "arguments"); !slices.Equal(got, want) {
					t.Errorf("make argv %q, want %q", got, want)
				}
			})
		}
	}
}

// PMS 12.3.15, algorithm 12.4. The result must be available while sourcing
// the ebuild, before any phase, and in each separately restored phase.
func TestPMSLibdirLookup(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"unset", "empty", "missing", "blank", "nested"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				r := phaseStateRequestForEAPI(t, api, `readonly libdir=application libdir_var=application
[[ $(type -t get_libdir) == function ]] || die "get_libdir is not internal"
from_global=$(get_libdir)
src_configure() {
	printf '%s|%s' "$from_global" "$(get_libdir)" > "$T/configured"
}
src_install() {
	printf '%s' "$(get_libdir)" > "$T/installed"
}`)
				r.Env = map[string]string{"LIBDIR_": "libempty", "DEFAULT_ABI": "default", "LIBDIR_default": "ignored"}
				want := "lib"
				switch mode {
				case "empty":
					r.Env["ABI"] = ""
					want = "libempty"
				case "missing":
					r.Env["ABI"] = "other"
				case "blank":
					r.Env["ABI"] = "x86"
					r.Env["LIBDIR_x86"] = ""
					want = ""
				case "nested":
					r.Env["ABI"] = "x32"
					r.Env["LIBDIR_x32"] = "lib/x32"
					want = "lib/x32"
				}
				if err := os.Mkdir(r.SourceDir, 0755); err != nil {
					t.Fatal(err)
				}
				runPhaseStateSequence(t, r, true, "src_configure", "src_install")
				checkBuildFile(t, filepath.Join(r.TempDir, "configured"), want+"|"+want)
				checkBuildFile(t, filepath.Join(r.TempDir, "installed"), want)
				if mode == "unset" {
					tabletest.Feature(t, api, "get_libdir?", "Yes")
				}
			})
		}
	}
}

// Python's configure rejects an indeterminate cross build when only --host
// is supplied. Exercise the effective configuration and the real worker.
func TestNativeEconfBuildTuple(t *testing.T) {
	const host = "x86_64-pc-linux-gnu"
	root := t.TempDir()
	profile := filepath.Join(root, "repo", "profiles", "native")
	if err := os.MkdirAll(profile, 0755); err != nil {
		t.Fatal(err)
	}
	writeBuildFile(t, filepath.Join(profile, "make.defaults"), "CHOST="+host+"\n", 0644)
	if err := os.Symlink(profile, filepath.Join(root, "make.profile")); err != nil {
		t.Fatal(err)
	}
	cfg, err := portage.LoadEffectiveConfigWithEnvironment(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			r := buildCommandRequest(t, api, "src_configure() { econf; }", "")
			delete(r.Env, "CHOST")
			env, err := cfg.PackageExecutionEnvironmentFor("dev-lang/python-3.14.10_p1", "3.14", "gentoo", r.Env)
			if err != nil {
				t.Fatal(err)
			}
			r.Env = env
			runPhaseStateSequence(t, r, false, "src_configure")
			args := buildCommandArgs(t, r, "arguments")
			if !slices.Contains(args, "--host="+host) || !slices.Contains(args, "--build="+host) {
				t.Fatalf("incomplete native configure arguments %q", args)
			}
		})
	}
}
