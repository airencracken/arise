package phaseproto

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/docs/compatibility"
)

func TestMetadataWorkerEvaluatesEclassesWithoutRunningPhases(t *testing.T) {
	directory := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("base.eclass", `[[ -z ${_BASE_ECLASS-} ]] || return 0
_BASE_ECLASS=1
SLOT=3/7
KEYWORDS=amd64
IUSE="base"
BDEPEND="dev-lang/go"
RDEPEND="dev-libs/base"
RESTRICT=mirror
PROPERTIES=live
`)
	write("child.eclass", `inherit base
IUSE="child"
RDEPEND="dev-libs/child"
child_src_compile() { die "compile must not run"; }
EXPORT_FUNCTIONS src_compile
`)
	write("pkg-1.ebuild", `EAPI=8
inherit child base
IUSE="app"
RDEPEND="dev-libs/app"
BDEPEND+=" app-arch/unzip"
RESTRICT=fetch
PROPERTIES=interactive
DESCRIPTION="package ${PN} ${PV}"
SRC_URI="https://example.invalid/${P}.tar.gz"
[[ ${EBUILD_PHASE} == depend ]] || die "wrong metadata phase"
pkg_setup() { die "setup must not run"; }
`)
	request := Request{
		Protocol: Version, ID: "metadata-test", Command: "evaluate_metadata", EAPI: "8",
		Ebuild: filepath.Join(directory, "pkg-1.ebuild"), EclassDirs: []string{directory},
		Package: PackageIdentity{Category: "cat", PN: "pkg", PV: "1", PR: "r0", P: "pkg-1", PVR: "1", PF: "pkg-1", Slot: "0", Repository: "overlay"},
	}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	events, err := runWorkerCommand(exec.CommandContext(context.Background(), "bash", "--noprofile", "--norc", "-c", bashWorker), request)
	if err != nil {
		t.Fatalf("%v; events=%#v", err, events)
	}
	result, err := evaluatedMetadata(&metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "1", EAPI: "8", Repository: "overlay"}, events)
	if err != nil {
		t.Fatal(err)
	}
	for label, pair := range map[string][2]string{
		"slot": {result.SLOT, "3"}, "subslot": {result.Subslot, "7"}, "keywords": {result.KEYWORDS, "amd64"},
		"description": {result.DESCRIPTION, "package pkg 1"}, "source": {result.SRC_URI, "https://example.invalid/pkg-1.tar.gz"},
		"phases": {result.DEFINED_PHASES, "setup compile"}, "inherited": {result.INHERITED, "base child"},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s = %q, want %q", label, pair[0], pair[1])
		}
	}
	for label, pair := range map[string][2]string{
		"runtime dependencies": {result.RDEPEND, "dev-libs/app dev-libs/base dev-libs/child"},
		"build dependencies":   {result.BDEPEND, "app-arch/unzip dev-lang/go"},
		"use flags":            {result.IUSE, "app base child"},
		"restrictions":         {result.RESTRICT, "fetch mirror"},
		"properties":           {result.PROPERTIES, "interactive live"},
	} {
		got, want := strings.Fields(pair[0]), strings.Fields(pair[1])
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", label, got, want)
		}
	}
	for _, event := range events {
		if event.Kind == "phase" {
			t.Fatalf("metadata evaluation ran a phase: %#v", event)
		}
	}
}

func TestMetadataWorkerDoesNotHideBrokenInheritance(t *testing.T) {
	for _, body := range []string{
		"inherit missing\nSLOT=0\n",
		"inherit recursive\nSLOT=0\n",
	} {
		t.Run(strings.Fields(body)[1], func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "pkg-1.ebuild")
			if err := os.WriteFile(path, []byte("EAPI=8\n"+body), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(directory, "recursive.eclass"), []byte("inherit recursive\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			request := Request{Protocol: Version, ID: "broken", Command: "evaluate_metadata", EAPI: "8", Ebuild: path, EclassDirs: []string{directory}}
			events, err := runWorkerCommand(exec.CommandContext(context.Background(), "bash", "--noprofile", "--norc", "-c", bashWorker), request)
			if err == nil {
				t.Fatalf("broken inheritance succeeded: %#v", events)
			}
			for _, event := range events {
				if event.Kind == "metadata" {
					t.Fatalf("broken inheritance produced metadata: %#v", event)
				}
			}
		})
	}
}

func TestEvaluatedMetadataRejectsMissingRequiredFields(t *testing.T) {
	source := &metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "1", EAPI: "8"}
	for _, events := range [][]Event{
		{{Kind: "metadata", Class: "EAPI", Message: "8"}},
		{{Kind: "metadata", Class: "EAPI", Message: "7"}, {Kind: "metadata", Class: "SLOT", Message: "0"}},
	} {
		if got, err := evaluatedMetadata(source, events); err == nil || got != nil {
			t.Fatalf("incomplete metadata accepted: %#v (%v)", got, err)
		}
	}
}

func TestEvaluateMetadataHonorsCancellationBeforeWorkerLaunch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := EvaluateMetadata(ctx, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled evaluation: %v", err)
	}
}

// TeX Live has generated SRC_URI lists over 600 KiB. A line of this size
// must survive the worker protocol without quadratic shell processing.
func TestMetadataLongField(t *testing.T) {
	dir := t.TempDir()
	eb := filepath.Join(dir, "pkg-1.ebuild")
	uri := strings.Repeat("https://example.invalid/x.tar.xz\n\t", 20000)
	special := "quote \" slash \\ dollars $ & café\n\r\t\b\f"
	for i := 1; i < 32; i++ {
		special += string(rune(i))
	}
	if err := os.WriteFile(eb, []byte("EAPI=8\nSLOT=0\nSRC_URI='"+uri+"'\nDESCRIPTION='"+special+"'\n"), 0644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	req := Request{Protocol: Version, ID: "large", Command: "evaluate_metadata", EAPI: "8", Ebuild: eb}
	events, err := runWorkerCommand(exec.CommandContext(ctx, "bash", "--noprofile", "--norc", "-c", bashWorker), req)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, event := range events {
		if event.Kind == "metadata" {
			got[event.Class] = event.Message
		}
	}
	if got["SRC_URI"] != uri || got["DESCRIPTION"] != special {
		t.Fatalf("got %d URI bytes and %q", len(got["SRC_URI"]), got["DESCRIPTION"])
	}
}

// PMS 7.3.1 and 10.2. Eclass variables accumulate after ebuild values.
// Starting with EAPI 8 this includes PROPERTIES and RESTRICT.
func TestPMSMetadataInheritance(t *testing.T) {
	for _, level := range []string{"7", "8", "9"} {
		t.Run(level, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, body string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
			}
			dependencies := func(name string) string {
				body := "REQUIRED_USE=" + name + "\n"
				for _, key := range []string{"BDEPEND", "DEPEND", "PDEPEND", "RDEPEND", "IDEPEND"} {
					if key != "IDEPEND" || level != "7" {
						body += key + "=cat/" + name + "\n"
					}
				}
				return body
			}
			write("_inner-1.eclass", `[[ $ECLASS == _inner-1 ]] || die inner
IUSE=inner
RESTRICT=mirror
PROPERTIES=live
`+dependencies("inner"))
			write("outer.eclass", `inherit _inner-1
[[ $ECLASS == outer ]] || die outer
IUSE=outer
RESTRICT=strip
PROPERTIES=test_network
`+dependencies("outer"))
			const name = "pkg-1.ebuild"
			header := "EAPI=" + level + "\nSLOT=0\n"
			write(name, header+dependencies("local")+"inherit outer\nIUSE=local\nRESTRICT=fetch\nPROPERTIES=interactive\n")
			req := Request{Protocol: Version, ID: "inherit", Command: "evaluate_metadata", EAPI: level, Ebuild: filepath.Join(dir, name), EclassDirs: []string{dir}}
			run := func() ([]Event, error) {
				return runWorkerCommand(exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", bashWorker), req)
			}
			events, err := run()
			if err != nil {
				t.Fatalf("%v: %v", err, events)
			}
			m, err := evaluatedMetadata(&metadata.PackageMetadata{EAPI: level, Category: "cat", Package: "pkg", Version: "1"}, events)
			if err != nil {
				t.Fatal(err)
			}
			restrict, props := "fetch", "interactive"
			if level != "7" {
				restrict += " mirror strip"
				props += " live test_network"
			}
			if m.IUSE != "local inner outer" || m.INHERITED != "_inner-1 outer" || m.RESTRICT != restrict || m.PROPERTIES != props {
				t.Fatalf("unexpected accumulation: %+v", m)
			}
			if m.DEFINED_PHASES != "-" || m.REQUIRED_USE != "local inner outer" {
				t.Fatalf("empty phases %q, REQUIRED_USE %q", m.DEFINED_PHASES, m.REQUIRED_USE)
			}
			for key, got := range map[string]string{"DEPEND": m.DEPEND, "RDEPEND": m.RDEPEND, "BDEPEND": m.BDEPEND, "PDEPEND": m.PDEPEND, "IDEPEND": m.IDEPEND} {
				want := "cat/local cat/inner cat/outer"
				if level == "7" && key == "IDEPEND" {
					want = ""
				}
				if got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
			write("default.eclass", "IUSE=bad\n")
			write("9bad.eclass", "IUSE=bad\n")
			for _, bad := range []string{"EAPI=999", "inherit default", "inherit 9bad", "inherit ../escape"} {
				write(name, header+bad+"\n")
				events, err = run()
				if err == nil {
					t.Errorf("accepted %q", bad)
				}
				for _, event := range events {
					if event.Kind == "metadata" {
						t.Errorf("published metadata for %q", bad)
						break
					}
				}
			}
			write(name, header+"DEPEND=cat/build\nsrc_compile() { :; }\n")
			events, err = run()
			if err != nil {
				t.Fatal(err)
			}
			m, err = evaluatedMetadata(&metadata.PackageMetadata{EAPI: level, Category: "cat", Package: "pkg", Version: "1"}, events)
			if err != nil {
				t.Fatal(err)
			}
			if m.DEPEND != "cat/build" || m.RDEPEND != "" || m.DEFINED_PHASES != "compile" {
				t.Fatalf("independent dependencies and phase list: %+v", m)
			}
			tabletest.Feature(t, level, "RDEPEND=DEPEND?", tabletest.Yes(m.RDEPEND == m.DEPEND))
			tabletest.Feature(t, level, "Supports DEFINED_PHASES?", "Yes")
			tabletest.Feature(t, level, "Supports PROPERTIES?", "Yes")
			if level != "7" {
				tabletest.Feature(t, level, "Accumulates PROPERTIES?", "Yes")
				tabletest.Feature(t, level, "Accumulates RESTRICT?", "Yes")
			}
		})
	}
}

func TestPMSEAPIEvent(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			source := &metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "1", EAPI: api}
			for _, level := range []string{api, " " + api, api + "\n", api + " ", "0" + api, ""} {
				got, err := evaluatedMetadata(source, []Event{{Kind: "metadata", Class: "EAPI", Message: level}, {Kind: "metadata", Class: "SLOT", Message: "0"}})
				if level == api {
					if err != nil || got == nil || got.EAPI != level {
						t.Errorf("valid event rejected: %v %v", got, err)
					}
				} else if !errors.Is(err, ErrInvalidEbuild) || got != nil {
					t.Errorf("%q: %v %v", level, got, err)
				}
			}
		})
	}
}
