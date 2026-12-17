package phaseproto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

// PMS 12.3.1, 12.3.15 and 12.3.17. Exercise extraction in the real phase
// with package globals, recoverable errors and names outside the image.
func TestPMSUnpackBehavior(t *testing.T) {
	cases := map[string]string{
		"readonly": `readonly archive=own source=own basename=own output=own temporary=own failed=own
src_unpack() { unpack sample.GZ; }`,
		"nonfatal": `src_unpack() {
 nonfatal unpack broken.GZ sample.GZ && die "corrupt archive succeeded"
 [[ $(<broken) == old && ! -e sample ]] || die "continued unpack after error"
 nonfatal unpack && die "empty unpack succeeded"
 unpack sample.GZ
}`,
		"order": `src_unpack() { unpack one.tar two.tar; }`,
		"unknown": `src_unpack() {
 unpack unrelated.raw ./unknown.blob > "$T/out" 2> "$T/err" || die
 [[ ! -s $T/out && ! -s $T/err ]] || die "noisy skip"
}`,
		"unknown-path": `src_unpack() { unset DISTDIR; unpack source.txt; }`,
		"status": `gzip() { printf partial; return 23; }
src_unpack() {
	nonfatal unpack sample.GZ
	[[ $? == 23 && ! -e sample ]] || die "masked error or published partial output"
	touch "$T/recovered"
}`,
		"link": `src_unpack() { unpack sample.GZ; }`,
		"mode-failure": `src_unpack() {
 PATH="$DISTDIR:$PATH" nonfatal unpack sample.GZ && die "permission failure hidden"
 touch "$T/recovered"
}`,
		"directory": `src_unpack() {
 nonfatal unpack subdir/broken.tar && die "directory is not a tarball"
 touch "$T/recovered"
}`,
		"deb-state": `readonly version=own scratch=own archives=own
ar() { echo 'another ar'; }
deb2targz() { printf member > input.tar.xz; }
src_unpack() { unpack bundle.deb; }`,
	}
	for _, api := range []string{"7", "8", "9"} {
		for mode, body := range cases {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				r := phaseStateRequestForEAPI(t, api, body)
				dist := t.TempDir()
				r.Env = map[string]string{"DISTDIR": dist}
				put := func(dir, name, contents string) { writeBuildFile(t, filepath.Join(dir, name), contents, 0644) }
				put(dist, "sample.GZ", string(gzipBytes(t, []byte("payload"))))
				switch mode {
				case "nonfatal":
					put(dist, "broken.GZ", "not gzip")
					put(r.WorkDir, "broken", "old")
				case "order":
					put(dist, "one.tar", string(sourceTar(t, map[string]string{"file": "first"})))
					put(dist, "two.tar", string(sourceTar(t, map[string]string{"file": "second"})))
				case "unknown":
					put(dist, "unrelated.raw", "ignore")
					put(r.WorkDir, "unknown.blob", "ignore")
				case "link":
					put(dist, "outside", "untouched")
					if err := os.Symlink(filepath.Join(dist, "outside"), filepath.Join(r.WorkDir, "sample")); err != nil {
						t.Fatal(err)
					}
				case "directory":
					if err := os.MkdirAll(filepath.Join(r.WorkDir, "subdir/broken.tar"), 0755); err != nil {
						t.Fatal(err)
					}
				case "mode-failure":
					writeBuildFile(t, filepath.Join(dist, "chmod"), "#!/bin/sh\nexit 14\n", 0755)
				case "deb-state":
					put(dist, "bundle.deb", "deb")
				}
				runPhaseStateSequence(t, r, false, "src_unpack")
				switch mode {
				case "order":
					checkBuildFile(t, filepath.Join(r.WorkDir, "file"), "second")
				case "unknown":
					entries, err := os.ReadDir(r.WorkDir)
					if err != nil || len(entries) != 1 || entries[0].Name() != "unknown.blob" {
						t.Fatalf("unexpected files %v: %v", entries, err)
					}
				case "unknown-path":
					if entries, err := os.ReadDir(r.WorkDir); err != nil || len(entries) != 0 {
						t.Fatalf("unexpected files %v: %v", entries, err)
					}
				case "status", "mode-failure", "directory":
					checkBuildFile(t, filepath.Join(r.TempDir, "recovered"), "")
				case "deb-state":
					checkBuildFile(t, filepath.Join(r.WorkDir, "data.tar.xz"), "member")
				default:
					checkBuildFile(t, filepath.Join(r.WorkDir, "sample"), "payload")
					if mode == "link" {
						checkBuildFile(t, filepath.Join(dist, "outside"), "untouched")
					}
				}
				files, err := os.ReadDir(r.WorkDir)
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range files {
					if strings.HasPrefix(f.Name(), ".arise-") {
						t.Errorf("temporary file %s", f.Name())
					}
				}
			})
		}
	}
}

// PMS 12.3.15. Restore the old docinto destination on every exit.
func TestPMSInstallDocs(t *testing.T) {
	cases := map[string]string{
		"default":      "readonly candidate=application",
		"declared":     "declare DOCS",
		"empty":        "DOCS=(); HTML_DOCS=''",
		"array":        `DOCS=("two words" sub); HTML_DOCS=("page name")`,
		"scalar":       `DOCS="alpha bet*"; HTML_DOCS="index.*"`,
		"status":       "DOCS=(alpha); HTML_DOCS=(missing)",
		"doc-failure":  `DOCS=(absent); HTML_DOCS=(index.html)`,
		"html-failure": `DOCS=(alpha); HTML_DOCS=(missing)`,
	}
	for _, api := range []string{"7", "8", "9"} {
		for mode, setup := range cases {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				invoke := "einstalldocs || die"
				if strings.HasSuffix(mode, "-failure") {
					invoke = `nonfatal einstalldocs
 [[ $? != 0 ]] || die "ignored documentation failure"`
				}
				if mode == "status" {
					invoke = `(
	dodoc() { [[ $2 == alpha ]] && return 23; return 24; }
	nonfatal einstalldocs
	[[ $? == 23 ]]
) || die "did not stop at first dodoc failure"`
				}
				global := ""
				if mode == "default" {
					global = setup + "\n"
					setup = ""
				}
				r := phaseStateRequestForEAPI(t, api, global+"src_install() {\n docinto saved\n"+setup+"\n"+invoke+"\n dodoc after\n}")
				if err := os.MkdirAll(filepath.Join(r.SourceDir, "sub"), 0755); err != nil {
					t.Fatal(err)
				}
				for _, file := range []string{"README.local", "ChangeLog", "alpha", "beta", "two words", "sub/example", "index.html", "page name", "after"} {
					writeBuildFile(t, filepath.Join(r.SourceDir, file), file, 0644)
				}
				writeBuildFile(t, filepath.Join(r.SourceDir, "NEWS"), "", 0644)
				runPhaseStateSequence(t, r, false, "src_install")
				doc := filepath.Join(r.ImageDir, "usr/share/doc/state-probe-1")
				checkBuildFile(t, filepath.Join(doc, "saved/after"), "after")
				want := map[string][]string{
					"default":      {"README.local", "ChangeLog"},
					"declared":     {"README.local", "ChangeLog"},
					"array":        {"two words", "sub/example", "html/page name"},
					"scalar":       {"alpha", "beta", "html/index.html"},
					"html-failure": {"alpha"},
				}[mode]
				for _, file := range want {
					checkBuildFile(t, filepath.Join(doc, file), strings.TrimPrefix(file, "html/"))
				}
				count := 0
				if err := filepath.WalkDir(doc, func(path string, d os.DirEntry, err error) error {
					if err == nil && !d.IsDir() {
						count++
					}
					return err
				}); err != nil || count != len(want)+1 {
					t.Errorf("saw %d files, want %d: %v", count, len(want)+1, err)
				}
				if mode == "array" {
					tabletest.Feature(t, api, "einstalldocs?", "Yes")
				}
			})
		}
	}
}

func TestPMSDebugOutput(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			r := phaseStateRequestForEAPI(t, api, `probe_debug() {
 debug-print "silent sentinel" || die
 debug-print-function example "first arg" second || die
 debug-print-section "group" name || die
}
probe_debug
src_unpack() {
 probe_debug
 { set -x; probe_debug; set +x; } 2> "$T/trace"
}`)
			r.ID, r.Command, r.Phase = "debug", "run_phase", "src_unpack"
			events, err := runConstraintWorker(t, r)
			if err != nil || strings.Contains(eventText(events), "silent sentinel") || strings.Contains(eventText(events), "entering function") || strings.Contains(eventText(events), "now in section") {
				t.Fatalf("debug output %v: %v", events, err)
			}
			data, err := os.ReadFile(filepath.Join(r.TempDir, "trace"))
			if err != nil || !strings.Contains(string(data), "debug-print 'example: entering function' 'first arg' second") || !strings.Contains(string(data), "debug-print 'now in section group name'") {
				t.Errorf("debug forwarding %q: %v", data, err)
			}
		})
	}
}
