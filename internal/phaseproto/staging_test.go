package phaseproto

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

func stagedBuild(t *testing.T, api, body string) Request {
	t.Helper()
	r := phaseStateRequestForEAPI(t, api, body)
	if err := os.Mkdir(r.SourceDir, 0755); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPMSInstallDestinations(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, mode := range []string{"ordinary", "prefix"} {
				t.Run(mode, func(t *testing.T) {
					r := stagedBuild(t, api, `src_install() {
	insopts -m0600
	exeopts -m0700
	diropts -m0710
	into "/opt/tool kit"
	insinto /opt/data
	exeinto /opt/exec
	docinto "user guide"
	for path in "/opt/tool kit" /opt/data /opt/exec "/usr/share/doc/$PF/user guide"; do
		[[ -d $ED$path && $(stat -c %a "$ED$path") == 755 ]] || die "missing or wrong mode: $path"
	done
	chmod 0750 "$ED/opt/data" || die
	insinto /opt/data
	printf probe > sample
	dodir /var/example
	# EAPIs 8 and 9 prune empty directories after src_install.
	: > "$ED/var/example/keep" || die
	doconfd sample
	doenvd sample
	doheader sample
	doinitd sample
	dobin sample
	doins sample
	doexe sample
	dodoc sample
	docinto /
	newdoc sample top
}`)
					if mode == "prefix" {
						r.EPrefix = "/opt/gentoo"
					}
					runPhaseStateSequence(t, r, false, "src_install")
					config, script := os.FileMode(0644), os.FileMode(0755)
					if api == "7" {
						config, script = 0600, 0700
					}
					for path, want := range map[string]os.FileMode{
						"opt/tool kit/bin/sample": 0755, "opt/data": 0750, "opt/data/sample": 0600, "opt/exec/sample": 0700,
						"var/example": 0710, "etc/init.d/sample": script, "etc/conf.d/sample": config,
						"etc/env.d/sample": config, "usr/include/sample": config,
						"usr/share/doc/state-probe-1/user guide/sample": 0644, "usr/share/doc/state-probe-1/top": 0644,
					} {
						info, err := os.Stat(filepath.Join(r.ImageDir, r.EPrefix, path))
						if err != nil {
							t.Error(err)
							continue
						}
						if info.Mode().Perm() != want {
							t.Errorf("%s: mode %o, want %o", path, info.Mode().Perm(), want)
						}
						if r.EPrefix != "" {
							if _, err := os.Stat(filepath.Join(r.ImageDir, path)); !os.IsNotExist(err) {
								t.Errorf("also staged outside Prefix: %s (%v)", path, err)
							}
						}
					}
					if mode == "ordinary" && api != "7" {
						for _, cmd := range []string{"doins?", "doexe?"} {
							tabletest.Feature(t, api, cmd, "Yes")
						}
						for _, cmd := range []string{"doconfd?", "doenvd?", "doheader?", "doinitd?"} {
							tabletest.Feature(t, api, cmd, "No")
						}
					}
				})
			}
			t.Run("arity", func(t *testing.T) {
				r := stagedBuild(t, api, `src_install() {
	insinto /original
	insopts -m 0600
	for cmd in into insinto exeinto docinto; do
		nonfatal "$cmd" /bad extra && die "accepted extra argument to $cmd"
		if [[ $cmd == docinto ]]; then
			nonfatal docinto "" && die "accepted empty docinto path"
		else
			nonfatal "$cmd" && die "accepted missing argument to $cmd"
		fi
	done
	echo sample > file
	doins file
	insopts || die "reset insopts"
	newins file reset
	[[ $(stat -c %a "$ED/original/reset") == 755 ]] || die "insopts retained a mode"
}`)
				runPhaseStateSequence(t, r, false, "src_install")
				info, err := os.Stat(filepath.Join(r.ImageDir, "original/file"))
				if err != nil || info.Mode().Perm() != 0600 {
					t.Fatalf("failed option change altered state: %v %v", info, err)
				}
			})
		})
	}
}

func TestPMSStaging(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, cmd := range []string{"docompress", "dostrip"} {
				t.Run(cmd, func(t *testing.T) {
					r := stagedBuild(t, api, `src_prepare() { `+cmd+` /opt; echo ran > "$T/continued"; }`)
					r.ID, r.Command, r.Phase = "wrong-phase", "run_phase", "src_prepare"
					events, err := runConstraintWorker(t, r)
					if err == nil || !strings.Contains(eventText(events), cmd) {
						t.Fatalf("wrong phase was not diagnosed: %v %+v", err, events)
					}
					if _, err := os.Stat(filepath.Join(r.TempDir, "continued")); !os.IsNotExist(err) {
						t.Errorf("continued after %s (%v)", cmd, err)
					}
				})
			}
			t.Run("root", func(t *testing.T) {
				r := stagedBuild(t, api, `src_install() {
	mkdir -p "$ED/usr/share/man/man1"
	printf '%0400d' 0 > "$ED/usr/share/man/man1/page.1"
	docompress -x /
	docompress /usr/share/man/man1
}
pkg_preinst() { [[ -f $ED/usr/share/man/man1/page.1 ]] || die "root exclusion ignored"; }`)
				runPhaseStateSequence(t, r, false, "src_install", "pkg_preinst")
			})
			t.Run("prefix", func(t *testing.T) {
				r := stagedBuild(t, api, `src_install() {
	local doc=$ED/usr/share/doc/$PF
	mkdir -p "$doc/html" "$ED/opt/book/skip" "$ED/opt/book/skipper"
	for name in intro plain skip/note skipper/note; do printf '%0400d' 0 > "$ED/opt/book/$name"; done
	cp "$ED/opt/book/intro" "$doc/html/index"
	ln -s "$EPREFIX/opt/book/intro" "$ED/opt/book/link"
	ln -s ../link "$ED/opt/book/skipper/chain"
	docompress /opt/book /opt//book/./intro /opt/book /missing
	docompress -x /opt//book/./skip/// /opt/book/plain
	docompress /opt/book/skip/note /opt/book/plain
	[[ -f $ED/opt/book/intro && ! -e $ED/opt/book/intro.gz ]] || die "early compression"
}
pkg_preinst() {
	[[ -f $ED/opt/book/intro.gz && -f $ED/opt/book/skipper/note.gz ]] || die "compression missing before preinst"
	[[ -f $ED/opt/book/plain && -f $ED/opt/book/skip/note && -f $ED/usr/share/doc/$PF/html/index ]] || die "exclusion ignored"
	[[ $(readlink "$ED/opt/book/link.gz") == "$EPREFIX/opt/book/intro.gz" ]] || die "absolute Prefix link"
	[[ $(readlink "$ED/opt/book/skipper/chain.gz") == ../link.gz ]] || die "relative chain"
}`)
				r.EPrefix = "/opt/gentoo"
				runPhaseStateSequence(t, r, true, "src_install", "pkg_preinst")
				tabletest.Feature(t, api, "Supports controllable compression and docompress?", "Yes")
			})
			t.Run("empty", func(t *testing.T) {
				r := stagedBuild(t, api, `src_install() {
	local -a paths=()
	docompress "${paths[@]}" || die
	docompress -x "${paths[@]}" || die
	dostrip "${paths[@]}" || die
	dostrip -x "${paths[@]}" || die
	mkdir -p "$ED/usr/share/doc/$PF" || die
	printf '%0400d' 0 > "$ED/usr/share/doc/$PF/page"
}`)
				runPhaseStateSequence(t, r, false, "src_install")
				if _, err := os.Stat(filepath.Join(r.ImageDir, "usr/share/doc/state-probe-1/page.gz")); err != nil {
					t.Fatal(err)
				}
			})
			t.Run("aliases", func(t *testing.T) {
				r := stagedBuild(t, api, `src_install() {
	local doc=$ED/usr/share/doc/$PF
	mkdir -p "$doc/html" || die
	printf '%0400d' 0 > "$doc/page"
	ln -s page "$doc/link" || die
	ln -s ../link "$doc/html/alias" || die
	cp "$doc/page" "$doc/manual" || die
	ln "$doc/manual" "$doc/html/manual" || die
}`)
				runPhaseStateSequence(t, r, false, "src_install")
				for _, f := range []string{"html/alias", "link", "page", "manual", "html/manual"} {
					checkBuildFile(t, filepath.Join(r.ImageDir, "usr/share/doc/state-probe-1", f), strings.Repeat("0", 400))
				}
			})
			t.Run("outside", func(t *testing.T) {
				r := stagedBuild(t, api, `src_install() {
	mkdir -p "$ED/usr" || die
	ln -s "$OUTSIDE" "$ED/usr/share" || die
	docompress /usr/share/doc/guides
}`)
				other := t.TempDir()
				r.Env = map[string]string{"OUTSIDE": other}
				for _, dir := range []string{"info", "doc/guides"} {
					if err := os.MkdirAll(filepath.Join(other, dir), 0755); err != nil {
						t.Fatal(err)
					}
				}
				text := strings.Repeat("outside", 60)
				for _, f := range []string{"info/dir", "doc/guides/plain"} {
					writeBuildFile(t, filepath.Join(other, f), text, 0644)
				}
				runPhaseStateSequence(t, r, false, "src_install")
				for _, f := range []string{"info/dir", "doc/guides/plain"} {
					checkBuildFile(t, filepath.Join(other, f), text)
				}
			})
			t.Run("compressed", func(t *testing.T) {
				raw := make([]byte, 256)
				for i := range raw {
					raw[i] = byte(i)
				}
				for _, tool := range []string{"gzip", "bzip2", "xz", "zstd"} {
					r := stagedBuild(t, api, `src_install() { insinto /usr/share/doc/$PF; doins packed*; }`)
					r.Env = map[string]string{"PORTAGE_COMPRESS": tool}
					cmd := exec.CommandContext(t.Context(), tool, "-c")
					cmd.Stdin = bytes.NewReader(raw)
					packed, err := cmd.Output()
					if err != nil || len(packed) <= 128 {
						t.Fatalf("%s fixture: %d bytes, %v", tool, len(packed), err)
					}
					files := map[string]string{"packed": string(packed)}
					if tool == "zstd" {
						// A valid stream may start with any of 16 skippable
						// frame types. Use a zero-length payload for each.
						var stream bytes.Buffer
						for magic := byte(0x50); magic <= 0x5f; magic++ {
							header := []byte{magic, 0x2a, 0x4d, 0x18, 0, 0, 0, 0}
							name := fmt.Sprintf("packed-%x", magic)
							files[name] = string(header) + string(packed)
							stream.WriteString(files[name])
						}
						verify := exec.CommandContext(t.Context(), "zstd", "-tq")
						verify.Stdin = &stream
						if out, err := verify.CombinedOutput(); err != nil {
							t.Fatalf("invalid skippable frame stream: %v %s", err, out)
						}
					}
					for name, data := range files {
						writeBuildFile(t, filepath.Join(r.SourceDir, name), data, 0644)
					}
					runPhaseStateSequence(t, r, false, "src_install")
					for name, data := range files {
						checkBuildFile(t, filepath.Join(r.ImageDir, "usr/share/doc/state-probe-1", name), data)
					}
				}
			})
		})
	}
}

func eventText(events []Event) string {
	var out strings.Builder
	for _, event := range events {
		if event.Kind == "log" {
			out.WriteString(event.Message)
		}
	}
	return out.String()
}

func TestPMSStripPolicy(t *testing.T) {
	dir := installStripFixtures(t)
	member, err := os.ReadFile(filepath.Join(dir, "member.o"))
	if err != nil {
		t.Fatal(err)
	}
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			t.Run("overlap", func(t *testing.T) {
				r := stagedBuild(t, api, `RESTRICT=strip
src_install() {
	mkdir -p "$ED/opt/bin" || die
	cp input "$ED/opt/bin/tool" || die
	ln -s "$OUTSIDE" "$ED/alias" || die
	dostrip /opt/bin/tool /opt/bin /opt /opt/bin/tool /alias/bin
}`)
				other := t.TempDir()
				if err := os.Mkdir(filepath.Join(other, "bin"), 0755); err != nil {
					t.Fatal(err)
				}
				r.Env = map[string]string{"OUTSIDE": other}
				r.Policy = ExecutionPolicy{Configured: true, Strip: true}
				r.EPrefix = "/opt/test"
				writeBuildFile(t, filepath.Join(r.SourceDir, "input"), string(member), 0644)
				writeBuildFile(t, filepath.Join(other, "bin/tool"), string(member), 0644)
				runPhaseStateSequence(t, r, false, "src_install")
				checkBuildFile(t, filepath.Join(other, "bin/tool"), string(member))
				data, err := os.ReadFile(filepath.Join(r.ImageDir, r.EPrefix, "opt/bin/tool"))
				if err != nil || bytes.Equal(data, member) {
					t.Fatalf("queued object not stripped: %v", err)
				}
				tabletest.Feature(t, api, "Supports controllable stripping and dostrip?", "Yes")
			})
			for _, tc := range []struct {
				name, features, metadata, source, use, argument string
				selected, other                                 bool
			}{
				{"active", "", "", "debug? ( strip )", "debug", "", false, false},
				{"inactive", "", "", "debug? ( strip )", "", "", true, true},
				{"nested", "", "", "!debug? ( keep? ( strip ) )", "keep", "dostrip /opt/one", true, false},
				{"opt-in", "", "strip", "strip", "", "dostrip /opt/one /opt/one", true, false},
				{"metadata", "", "strip", "", "", "dostrip /opt/one", true, false},
				{"nostrip", "nostrip", "strip", "strip", "", "dostrip /opt/one", false, false},
				{"root", "", "", "", "", "dostrip -x /", false, false},
				{"excluded", "", "", "", "", "dostrip -x /opt//./one/; dostrip /opt /opt/one", false, true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					r := stagedBuild(t, api, `IUSE="debug keep"
RESTRICT="`+tc.source+`"
src_install() {
	mkdir -p "$ED/opt" || die
	cp input "$ED/opt/one" || die
	cp input "$ED/opt/other" || die
	`+tc.argument+`
}`)
					r.EPrefix = "/opt/test"
					policy, err := EvaluateExecutionPolicy(tc.features, tc.metadata, "", nil)
					if err != nil {
						t.Fatal(err)
					}
					r.Policy = policy
					r.Env = map[string]string{"USE": tc.use}
					writeBuildFile(t, filepath.Join(r.SourceDir, "input"), string(member), 0644)
					runPhaseStateSequence(t, r, false, "src_install")
					for path, strip := range map[string]bool{"one": tc.selected, "other": tc.other} {
						f := filepath.Join(r.ImageDir, r.EPrefix, "opt", path)
						got, err := os.ReadFile(f)
						if err != nil {
							t.Fatal(err)
						}
						if bytes.Equal(got, member) == strip {
							t.Errorf("%s: stripped=%t, want %t", path, !strip, strip)
						}
						out, err := exec.CommandContext(t.Context(), "readelf", "-S", f).CombinedOutput()
						if err != nil || bytes.Contains(out, []byte(".debug_info")) == strip {
							t.Errorf("%s: wrong debug sections, %v", path, err)
						}
					}
				})
			}
		})
	}
}

// Cyrus SASL and dnsmasq use Portage's no-argument shorthand for docinto /.
func TestDocintoPortageReset(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"ordinary", "prefix"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				r := stagedBuild(t, api, `src_install() {
	docinto
	[[ -d $ED/usr/share/doc/$PF ]] || die "missing default destination"
	docinto "user guide"
	# A failed reset must not follow an image link or lose the old setting.
	local docs=$ED/usr/share/doc/$PF
	mv "$docs" "$docs.saved" || die
	ln -s "$T" "$docs" || die
	nonfatal docinto && die "accepted redirected documentation directory"
	unlink "$docs" && mv "$docs.saved" "$docs" || die
	printf contents > guide
	dodoc guide
	docinto
	dodoc guide
	newdoc guide README
	docinto html
	newdoc guide index.html
}`)
				if mode == "prefix" {
					r.EPrefix = "/opt/gentoo"
				}
				runPhaseStateSequence(t, r, false, "src_install")
				base := filepath.Join(r.ImageDir, r.EPrefix, "usr/share/doc/state-probe-1")
				for _, rel := range []string{"user guide/guide", "guide", "README", "html/index.html"} {
					if data, err := os.ReadFile(filepath.Join(base, rel)); err != nil || string(data) != "contents" {
						t.Errorf("%s: got %q, %v", rel, data, err)
					}
				}
				if _, err := os.Lstat(filepath.Join(base, "user guide/README")); !os.IsNotExist(err) {
					t.Fatalf("stale docinto destination after reset: %v", err)
				}
			})
		}
	}
}

// rust-bin uses dosym -r before einstalldocs copies the package documentation.
func TestDocumentationDirectoryLink(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"ordinary", "prefix"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				r := stagedBuild(t, api, `src_install() {
	local docs=$ED/usr/share/doc/$PF target=/opt/$PF/share/doc/rust
	dodir "$target" /usr/share/doc
	if [[ $EAPI == 7 ]]; then
		ln -s "../../..$target" "$docs" || die
	else
		dosym -r "$target" "/usr/share/doc/$PF"
	fi
	printf contents > README || die
	local -a DOCS=( README )
	einstalldocs
	docinto "user guide"
	newdoc README intro
	[[ -L $docs && $(< "$ED$target/README") == contents && $(< "$ED$target/user guide/intro") == contents ]] || die "misplaced documentation"

	# Changing the link after docinto must not redirect a later write.
	unlink "$docs" || die
	ln -s "$T" "$ED/opt/redirect" || die
	local link
	for link in ../../../opt/redirect ../../../../outside ../../../missing "$T" "$PF"; do
		ln -s "$link" "$docs" || die
		nonfatal newdoc README leaked && die "newdoc accepted $link"
		nonfatal dodoc README && die "dodoc accepted $link"
		nonfatal docinto subdir && die "docinto accepted $link"
		unlink "$docs" || die
	done
	[[ ! -e "$T/user guide" && ! -e "$T/subdir" && ! -e "$ED/missing" ]] || die "escaped documentation directory"
}`)
				if mode == "prefix" {
					r.EPrefix = "/opt/gentoo"
				}
				runPhaseStateSequence(t, r, false, "src_install")
			})
		}
	}
}
