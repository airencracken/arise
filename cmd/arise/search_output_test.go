package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/color"
	"github.com/airencracken/arise/internal/nameindex"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/search"
)

func TestInstalledUseDisplayGroupsUseExpandState(t *testing.T) {
	old := color.UseColor
	color.UseColor = false
	t.Cleanup(func() { color.UseColor = old })

	installed := search.InstalledVersion{
		EnabledUSE: []string{"firmware", "python_single_target_python3_14", "abi_x86_64", "kernel_linux"},
		DisabledUSE: []string{
			"-ibm", "-systemd", "-python_single_target_python3_12",
			"-python_single_target_python3_13", "-abi_x86_x32",
		},
	}
	got := installedUseDisplay(
		installed,
		[]string{"PYTHON_SINGLE_TARGET", "ABI_X86", "KERNEL", "PYTHON_SINGLE_TARGET"},
		[]string{"ABI_X86", "KERNEL"},
	)
	want := `(firmware -ibm -systemd PYTHON_SINGLE_TARGET="python3_14 -python3_12 -python3_13")`
	if got != want {
		t.Fatalf("installed USE display = %q, want %q", got, want)
	}
}

func TestInstalledUseDisplayRemainsMeaningfulWithoutUseExpandConfiguration(t *testing.T) {
	old := color.UseColor
	color.UseColor = false
	t.Cleanup(func() { color.UseColor = old })

	installed := search.InstalledVersion{
		EnabledUSE:  []string{"firmware", "python_single_target_python3_14"},
		DisabledUSE: []string{"-systemd", "-python_single_target_python3_13"},
	}
	got := installedUseDisplay(installed, nil, nil)
	want := `(firmware python_single_target_python3_14 -systemd -python_single_target_python3_13)`
	if got != want {
		t.Fatalf("fallback installed USE display = %q, want %q", got, want)
	}
}

func TestDeclaredUseDisplayMatchesEixGrouping(t *testing.T) {
	old := color.UseColor
	color.UseColor = false
	t.Cleanup(func() { color.UseColor = old })

	got := declaredUseDisplay(
		"pi4 pi5 +python_targets_python3_12 python_targets_python3_13 abi_x86_64",
		[]string{"PYTHON_TARGETS", "ABI_X86"},
		[]string{"ABI_X86"},
	)
	want := `{pi4 pi5 abi_x86_64 PYTHON_TARGETS="+python3_12 python3_13"}`
	if got != want {
		t.Fatalf("declared USE display = %q, want %q", got, want)
	}
}

func TestDeclaredUseDisplayColorsOnlyEixBraces(t *testing.T) {
	old := color.UseColor
	color.UseColor = true
	t.Cleanup(func() { color.UseColor = old })

	got := declaredUseDisplay("+cmsis-dap ftdi", nil, nil)
	want := "\x1b[1m\x1b[33m{\x1b[0m+cmsis-dap ftdi\x1b[1m\x1b[33m}\x1b[0m"
	if got != want {
		t.Fatalf("colored declared USE display = %q, want %q", got, want)
	}
}

func TestAvailableVersionDisplayMatchesEixKeywordMarkers(t *testing.T) {
	old := color.UseColor
	color.UseColor = false
	t.Cleanup(func() { color.UseColor = old })

	tests := []struct {
		name     string
		keywords string
		want     string
	}{
		{name: "stable", keywords: "amd64 arm64", want: "1"},
		{name: "testing", keywords: "~amd64 arm64", want: "~1"},
		{name: "missing stable keyword", keywords: "-* arm arm64", want: "*1"},
		{name: "missing testing keyword", keywords: "-* ~arm ~arm64", want: "~*1"},
		{name: "unkeyworded", want: "**1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := availableVersionDisplay(search.VersionInfo{Version: "1", Keywords: test.keywords}, "amd64", nil)
			if got != test.want {
				t.Fatalf("available version = %q, want %q", got, test.want)
			}
		})
	}
}

func TestAvailableVersionDisplayMarksInstalledVersion(t *testing.T) {
	old := color.UseColor
	color.UseColor = true
	t.Cleanup(func() { color.UseColor = old })

	got := availableVersionDisplay(
		search.VersionInfo{Version: "3.0.81.2", Slot: "0", Keywords: "amd64"},
		"amd64",
		[]search.InstalledVersion{{Version: "3.0.81.2"}},
	)
	if !strings.Contains(got, "\x1b[32m") || !strings.Contains(got, "\x1b[7m") {
		t.Fatalf("installed available version lacks stable and inverse styles: %q", got)
	}
}

func TestInstalledSearchStylesAreVisuallyDistinct(t *testing.T) {
	old := color.UseColor
	color.UseColor = true
	t.Cleanup(func() { color.UseColor = old })

	marker := color.InstalledMarker("I")
	version := color.InstalledVersion("4.3.17-r4")
	for name, value := range map[string]string{"marker": marker, "version": version} {
		if !strings.Contains(value, "\x1b[") || !strings.Contains(value, "\x1b[7m") && name == "marker" {
			t.Fatalf("%s lacks installed styling: %q", name, value)
		}
	}
	if !strings.Contains(version, "\x1b[44m") || !strings.Contains(version, "\x1b[30m") {
		t.Fatalf("installed version does not match eix's black-on-blue styling: %q", version)
	}
}

func TestSearchUpgradeMarkerUsesHostPolicy(t *testing.T) {
	t.Setenv("ARCH", "amd64")
	t.Setenv("ACCEPT_KEYWORDS", "amd64")
	for _, tc := range []struct {
		name, accept, mask, keywords string
		want                         bool
	}{
		{"explicit stable before unlisted", "", "", "amd64 -*", true},
		{"uppercase foreign keyword", "", "", "amd64 ~TestArch", true},
		{"uppercase testing accepted", "sys-apps/arise ~TestArch", "", "~TestArch", true},
		{"accepted testing", "sys-apps/arise ~amd64", "", "~amd64", true},
		{"accepted for candidate subslot", "=sys-apps/arise-0.0.58:0/2::arise-overlay ~amd64", "", "~amd64", true},
		{"only accepted for previous subslot", "sys-apps/arise:0/1 ~amd64", "", "~amd64", false},
		{"testing without opt-in", "", "", "~amd64", false},
		{"testing accepted for other repository", "sys-apps/arise::gentoo ~amd64", "", "~amd64", false},
		{"foreign stable keyword", "", "", "arm64 ~amd64", false},
		{"accepted testing with package mask", "sys-apps/arise ~amd64", "=sys-apps/arise-0.0.58", "~amd64", false},
		{"live without keywords", "sys-apps/arise ~amd64", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, value := range map[string]string{
				"make.conf":               "ARCH=amd64\nACCEPT_KEYWORDS=amd64",
				"package.accept_keywords": tc.accept,
				"package.mask":            tc.mask,
			} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(value+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			previous := *portageConfigRoot
			*portageConfigRoot = root
			t.Cleanup(func() { *portageConfigRoot = previous })
			config, err := searchEffectiveConfig()
			if err != nil {
				t.Fatal(err)
			}
			result := search.SearchResult{
				Category: "sys-apps", Package: "arise", Repository: "arise-overlay",
				InstalledVersions: []search.InstalledVersion{{Version: "0.0.55", Slot: "0"}},
				VersionInfo:       []search.VersionInfo{{Version: "0.0.58", Slot: "0", Subslot: "2", Keywords: tc.keywords, Stable: tc.keywords == "arm64 ~amd64"}},
			}
			if got := searchUpgradeAvailable(result, config); got != tc.want {
				t.Errorf("upgrade marker = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestSearchPackageKeyFormatUsesNameIndex(t *testing.T) {
	oldVDB := *vdbDir
	t.Cleanup(func() { *vdbDir = oldVDB })
	*vdbDir = t.TempDir()
	db := t.TempDir()
	if err := nameindex.Write(nameindex.Path(db), []string{"dev-python/demo", "app-dev/demo", "virtual/demo", "misc/other"}); err != nil {
		t.Fatal(err)
	}
	oldFormat, oldExact, oldInstalled := *searchFormat, *searchExact, *searchInstalled
	t.Cleanup(func() { *searchFormat, *searchExact, *searchInstalled = oldFormat, oldExact, oldInstalled })
	*searchFormat = "<category>/<name>"
	for _, tt := range []struct {
		term   string
		exact  bool
		want   string
		status int
	}{
		{"DEMO", false, "app-dev/demo\ndev-python/demo\nvirtual/demo\n", 0},
		{"python", false, "dev-python/demo\n", 0},
		{"virtual/demo", true, "virtual/demo\n", 0},
		{"python", true, "", 1},
	} {
		*searchExact = tt.exact
		if !canUseNameIndex(tt.term) {
			t.Fatal("plain key format missed index")
		}
		got, status := captureInfoOutput(t, func() int { return runSearch([]string{tt.term}, db) })
		if got != tt.want || status != tt.status {
			t.Errorf("%s exact=%t: output %q exit %d", tt.term, tt.exact, got, status)
		}
	}
	*searchInstalled = true
	if canUseNameIndex("demo") {
		t.Fatal("ignored installed filter")
	}
	*searchInstalled = false
	*searchFormat += ":<slot>"
	if canUseNameIndex("demo") {
		t.Fatal("used name index for slot format")
	}
}

func TestSearchInstalledOutsideIndex(t *testing.T) {
	db, vdb := t.TempDir(), t.TempDir()
	if err := nameindex.Write(nameindex.Path(db), []string{"dev-lang/python", "virtual/python-tools"}); err != nil {
		t.Fatal(err)
	}
	for _, cpv := range []string{"dev-lang/python-3", "virtual/python-2", "virtual/python-3", "virtual/.merging-python-1", "virtual/python"} {
		if err := os.MkdirAll(filepath.Join(vdb, cpv), 0755); err != nil {
			t.Fatal(err)
		}
	}
	oldFormat, oldVDB, oldExact := *searchFormat, *vdbDir, *searchExact
	t.Cleanup(func() { *searchFormat, *vdbDir, *searchExact = oldFormat, oldVDB, oldExact })
	*searchFormat, *vdbDir, *searchExact = "<category>/<name>", vdb, true
	got, status := captureInfoOutput(t, func() int { return runSearch([]string{"PYTHON"}, db) })
	if status != 0 || got != "dev-lang/python\nvirtual/python\n" {
		t.Fatalf("exact output %q status %d", got, status)
	}
	*searchExact = false
	got, status = captureInfoOutput(t, func() int { return runSearch([]string{"python"}, db) })
	if status != 0 || got != "dev-lang/python\nvirtual/python\nvirtual/python-tools\n" {
		t.Fatalf("output %q status %d", got, status)
	}

	oldRepoOnly := *searchRepoOnly
	t.Cleanup(func() { *searchRepoOnly = oldRepoOnly })
	*searchRepoOnly = true
	got, status = captureInfoOutput(t, func() int { return runSearch([]string{"python"}, db) })
	if status != 0 || got != "dev-lang/python\nvirtual/python-tools\n" {
		t.Fatalf("repo-only: %q %d", got, status)
	}
}

func TestSearchUpgradeRequiredUse(t *testing.T) {
	policy := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, UseStableMask: []string{"ssl"}}
	row := search.SearchResult{Category: "cat", Package: "pkg", InstalledVer: "1", VersionInfo: []search.VersionInfo{{Version: "2", Keywords: "amd64", Slot: "0", IUSE: "+ssl", RequiredUse: "ssl"}}}
	if searchUpgradeAvailable(row, policy) {
		t.Fatal("suggested an update masked by REQUIRED_USE")
	}
	policy.ACCEPT_KEYWORDS = []string{"~amd64"}
	if !searchUpgradeAvailable(row, policy) {
		t.Fatal("ignored effective stable status")
	}
}

func TestPMSUpgradeAssertions(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			row := search.SearchResult{Category: "cat", Package: "pkg", InstalledVer: "1", VersionInfo: []search.VersionInfo{{Version: "2", EAPI: api, Stable: true, Keywords: "amd64", Slot: "0", IUSE: "a b +c"}}}
			for _, cfg := range []*portage.Config{nil, {}, {MakeConf: map[string]string{"ARCH": "amd64"}}} {
				v := &row.VersionInfo[0]
				v.RequiredUse = "^^ ( ( a? ( b ) ) c )"
				if searchUpgradeAvailable(row, cfg) {
					t.Errorf("marked a masked upgrade with policy %+v", cfg)
				}
				v.RequiredUse = "^^ ( a? ( b ) c )"
				if !searchUpgradeAvailable(row, cfg) {
					t.Errorf("missed a valid upgrade with policy %+v", cfg)
				}
				v.RequiredUse = "a? ( undeclared )"
				if searchUpgradeAvailable(row, cfg) {
					t.Errorf("ignored undeclared flag with policy %+v", cfg)
				}
			}
		})
	}
}
