package phaseproto

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

func writeBuildFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func checkBuildFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Errorf("%s = %q (%v), want %q", path, data, err, want)
	}
}

func sourceTar(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for name, body := range entries {
		h := tar.Header{Name: name, Mode: 0600, Size: int64(len(body)), Uid: 45812, Gid: 45812}
		if strings.HasSuffix(name, "/configure") {
			h.Mode = 0700
		}
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestPMSDefaultBuild(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, mode := range []string{"batch", "split"} {
				t.Run(mode, func(t *testing.T) {
					r := phaseStateRequestForEAPI(t, api, `ECONF_SOURCE=tools
pkg_setup() { SETUP=ready; }
src_prepare() { [[ $SETUP == ready ]] || die "lost setup state"; default; }
pkg_preinst() { [[ -f $D/usr/bin/probe ]] || die "missing staged program"; }
`)
					dist := t.TempDir()
					r.Env = map[string]string{"A": "src.TaR.Gz extra.patch", "DISTDIR": dist, "CHOST": "x86_64-pc-linux-gnu"}
					tarball := sourceTar(t, map[string]string{
						"state-probe-1/tools/configure": `#!/bin/sh
if [ "$1" = --help ]; then echo --with-sysroot; exit 0; fi
printf '%s\n' "$@" > configured
`,
						"state-probe-1/GNUmakefile": `all: configured
	cp configured program
check: program
	cp program tested
install: tested
	mkdir -p "$(DESTDIR)/usr/bin"
	cp tested "$(DESTDIR)/usr/bin/probe"
`,
						"state-probe-1/README.txt": "documentation",
						"state-probe-1/NEWS":       "",
					})
					writeBuildFile(t, filepath.Join(dist, "src.TaR.Gz"), string(gzipBytes(t, tarball)), 0644)
					writeBuildFile(t, filepath.Join(dist, "extra.patch"), "plain", 0644)
					runPhaseStateSequence(t, r, mode == "split", "pkg_setup", "src_unpack", "src_prepare", "src_configure", "src_compile", "src_test", "src_install", "pkg_preinst")
					data, err := os.ReadFile(filepath.Join(r.ImageDir, "usr/bin/probe"))
					if err != nil || !strings.Contains(string(data), "--with-sysroot=/\n") {
						t.Fatalf("installed configure arguments %q: %v", data, err)
					}
					doc := filepath.Join(r.ImageDir, "usr/share/doc/state-probe-1")
					checkBuildFile(t, filepath.Join(doc, "README.txt"), "documentation")
					if _, err := os.Stat(filepath.Join(doc, "NEWS")); !os.IsNotExist(err) {
						t.Errorf("empty NEWS installed: %v", err)
					}
					if mode == "batch" {
						tabletest.Format(t, api, 6, "2")
						tabletest.Format(t, api, 8, "6")
						tabletest.Feature(t, api, "Supports src_configure?", "Yes")
					}
				})
			}
			for _, phase := range []string{"src_configure", "src_compile", "src_install"} {
				t.Run(phase, func(t *testing.T) {
					r := phaseStateRequestForEAPI(t, api, phase+`() { default; touch "$T/continued"; }`)
					if err := os.Mkdir(r.SourceDir, 0755); err != nil {
						t.Fatal(err)
					}
					writeBuildFile(t, filepath.Join(r.SourceDir, "configure"), "#!/bin/sh\n[ \"$1\" = --help ] || exit 17\n", 0755)
					writeBuildFile(t, filepath.Join(r.SourceDir, "makefile"), "all install:\n\t@exit 17\n", 0644)
					r.ID, r.Command, r.Phase = "broken", "run_phase", phase
					events, err := runConstraintWorker(t, r)
					if err == nil {
						t.Fatalf("ignored failure in %s: %+v", phase, events)
					}
					if _, err := os.Stat(filepath.Join(r.TempDir, "continued")); !os.IsNotExist(err) {
						t.Errorf("continued after failing %s: %v", phase, err)
					}
				})
			}
		})
	}
}

func TestPMSEconfOptions(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			r := phaseStateRequestForEAPI(t, api, `src_configure() {
				ABI=amd64 LIBDIR_amd64=""
				[[ -z $(get_libdir) ]] || die "explicit empty LIBDIR ignored"
				econf
				mv args empty || die
				unset CBUILD CTARGET ABI
				econf --extra="two words"
				mv args plain || die
				ABI=amd64 LIBDIR_amd64=lib64 CBUILD=native CTARGET=target
				econf --exec-prefix=/opt/bin --prefix=/other --disable-feature
				mv args custom || die
				econf --libdir=/mine
				mv args override || die
				unset LIBDIR_amd64
				econf --libdir='/my path'
				FAIL_HELP=yes nonfatal econf
				[[ $? == 17 ]] || die "failed help probe ignored"
				nonfatal econf --broken
				[[ $? == 19 ]] || die "failed configure ignored"
			}`)
			r.Env = map[string]string{"CHOST": "host"}
			if err := os.Mkdir(r.SourceDir, 0755); err != nil {
				t.Fatal(err)
			}
			writeBuildFile(t, filepath.Join(r.SourceDir, "configure"), `#!/bin/sh
if [ "$1" = --help ];then
	[ "$FAIL_HELP" != yes ] || exit 17
	echo '--disable-silent-rules-extra --with-sysroot2 --enable-shared --enable-static+old'
	echo '--disable-dependency-tracking_test --with-sysroot.foo --with-sysrootXYZ'
	echo '--docdir=DIR --datarootdir=DIR --htmldir=DIR'
	printf -- '--disable-dependency-tracking'
	exit 0
fi
for arg; do
	[ "$arg" != --broken ] || exit 19
done
printf '%s\n' "$@" > args
`, 0755)
			runPhaseStateSequence(t, r, false, "src_configure")
			for _, name := range []string{"plain", "custom", "override", "args", "empty"} {
				data, err := os.ReadFile(filepath.Join(r.SourceDir, name))
				if err != nil {
					t.Fatal(err)
				}
				s := string(data)
				for _, bad := range []string{"--disable-silent-rules", "--with-sysroot=", "--disable-static"} {
					if strings.Contains(s, bad) {
						t.Errorf("matched longer option %s in %s", bad, s)
					}
				}
				if !strings.Contains(s, "--disable-dependency-tracking\n") || !strings.Contains(s, "--host=host\n") || strings.Contains(s, "--datarootdir=") != (api != "7") {
					t.Errorf("wrong defaults %q", s)
				}
				switch name {
				case "empty":
					if strings.Contains(s, "--libdir=") {
						t.Errorf("explicit empty LIBDIR: %q", s)
					}
				case "plain":
					if strings.Contains(s, "--build=") || strings.Contains(s, "--target=") || strings.Contains(s, "--libdir=") || !strings.HasSuffix(s, "--extra=two words\n") {
						t.Errorf("invented options or split argument: %s", s)
					}
				case "custom":
					if !strings.Contains(s, "--libdir=/opt/bin/lib64\n") || !strings.Contains(s, "--build=native\n") || !strings.Contains(s, "--target=target\n") || !strings.HasSuffix(s, "--exec-prefix=/opt/bin\n--prefix=/other\n--disable-feature\n") {
						t.Errorf("prefix/tuple error: %s", s)
					}
				case "override":
					// Algorithm 12.2 supplies a default. The original caller
					// arguments must follow it unchanged, exactly once.
					if strings.Count(s, "--libdir=") != 2 || !strings.Contains(s, "--libdir=/usr/lib64\n") || !strings.HasSuffix(s, "--libdir=/mine\n") {
						t.Errorf("missing default or misplaced override %q", s)
					}
				case "args":
					if strings.Count(s, "--libdir=") != 1 || !strings.HasSuffix(s, "--libdir=/my path\n") {
						t.Errorf("unmapped ABI changed caller override %q", s)
					}
				}
			}
		})
	}
}

func TestPMSDebugCommands(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			r := phaseStateRequestForEAPI(t, api, `check_debug() {
	for cmd in debug-print debug-print-function debug-print-section; do
		[[ $(type -t "$cmd") == function ]] || die "missing $cmd"
		"$cmd" "one two" three || die "$cmd failed"
	done
}
check_debug
src_unpack() { check_debug; }`)
			runPhaseStateSequence(t, r, false, "src_unpack")
		})
	}
}

func TestPMSEdo(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			r := phaseStateRequestForEAPI(t, api, `capture() {
	[[ $# == 3 && $1 == 'one two' && -z $2 && $3 == 'last' ]] || die arguments
	printf captured
}
src_unpack() {
	if [[ $EAPI != 9 ]]; then
		! declare -F edo || die "edo introduced too early"
		return 0
	fi
	[[ $(type -t edo) == function ]] || die "missing edo"
	edo capture "one two" "" last > "$T/out" 2> "$T/err" || die
	[[ $(<"$T/out") == captured && $(<"$T/err") == *capture*last* ]] || die logging
	nonfatal edo bash -c 'exit 17'
	[[ $? == 17 ]] || die "lost status"
}`)
			runPhaseStateSequence(t, r, false, "src_unpack")
			if api == "9" {
				tabletest.Feature(t, api, "edo?", "Yes")
			}
		})
	}
	t.Run("9/fatal", func(t *testing.T) {
		r := phaseStateRequestForEAPI(t, "9", `src_unpack() { edo false; touch "$T/continued"; }`)
		r.ID, r.Command, r.Phase = "edo-fail", "run_phase", "src_unpack"
		if events, err := runConstraintWorker(t, r); err == nil {
			t.Fatalf("ignored failure: %+v", events)
		}
		if _, err := os.Stat(filepath.Join(r.TempDir, "continued")); !os.IsNotExist(err) {
			t.Errorf("continued: %v", err)
		}
	})
}
