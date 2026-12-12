package binpkg

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPackagesIndexRoundTripCanonicalAndInherited(t *testing.T) {
	index := &PackagesIndex{
		Header: map[string]string{"VERSION": "0", "ARCH": "amd64"},
		Packages: []PackageIndexEntry{
			{"CPV": "app-test/pkg-2", "PATH": "app-test/pkg/pkg-2-2.gpkg.tar", "BUILD_ID": "2"},
			{"CPV": "app-test/pkg-1", "PATH": "app-test/pkg/pkg-1-1.gpkg.tar", "BUILD_ID": "1"},
		},
	}
	encoded, err := index.Encode(time.Unix(1_700_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(encoded, []byte("PACKAGES: 2\n")) ||
		bytes.Index(encoded, []byte("CPV: app-test/pkg-1")) > bytes.Index(encoded, []byte("CPV: app-test/pkg-2")) {
		t.Fatalf("non-canonical Packages index:\n%s", encoded)
	}
	parsed, err := ParsePackagesIndex(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Packages) != 2 || parsed.Packages[0]["ARCH"] != "amd64" {
		t.Fatalf("parsed index = %+v", parsed)
	}
}

func TestPackagesIndexRejectsAdversarialContracts(t *testing.T) {
	tests := map[string]string{
		"count":     "PACKAGES: 2\n\nCPV: app/pkg-1\nPATH: app/pkg-1.gpkg.tar\n\n",
		"traversal": "PACKAGES: 1\n\nCPV: app/pkg-1\nPATH: ../pkg.gpkg.tar\n\n",
		"duplicate": "PACKAGES: 1\n\nCPV: app/pkg-1\nCPV: app/pkg-2\nPATH: app/pkg.gpkg.tar\n\n",
		"missing":   "PACKAGES: 1\n\nCPV: app/pkg-1\n\n",
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := ParsePackagesIndex(strings.NewReader(input)); err == nil {
				t.Fatalf("ParsePackagesIndex() accepted %s", name)
			}
		})
	}
}

func TestSelectPackageInstanceUsesExactOrNewestBuildID(t *testing.T) {
	entries := []PackageIndexEntry{
		{"CPV": "app/pkg-1", "BUILD_ID": "2", "PATH": "two"},
		{"CPV": "app/pkg-1", "BUILD_ID": "10", "PATH": "ten"},
		{"CPV": "app/other-1", "BUILD_ID": "99", "PATH": "other"},
	}
	selected, err := SelectPackageInstance(entries, "app/pkg-1", "")
	if err != nil || selected["BUILD_ID"] != "10" {
		t.Fatalf("newest selection = %+v, %v", selected, err)
	}
	selected, err = SelectPackageInstance(entries, "app/pkg-1", "2")
	if err != nil || selected["PATH"] != "two" {
		t.Fatalf("exact selection = %+v, %v", selected, err)
	}
}

func TestPackagesIndexCrossReadsWithInstalledPortage(t *testing.T) {
	python, err := exec.LookPath("python3.14")
	if err != nil {
		t.Skip("installed Portage Python is unavailable")
	}
	index := &PackagesIndex{
		Header: map[string]string{"VERSION": "0", "ARCH": "amd64"},
		Packages: []PackageIndexEntry{{
			"CPV": "app-test/pkg-1", "PATH": "app-test/pkg/pkg-1-7.gpkg.tar",
			"BUILD_ID": "7", "SLOT": "0",
		}},
	}
	path := filepath.Join(t.TempDir(), "Packages")
	if err := WritePackagesIndex(path, index, time.Unix(1_700_000_000, 0)); err != nil {
		t.Fatal(err)
	}
	script := "import sys\nfrom portage.getbinpkg import PackageIndex\np=PackageIndex()\nwith open(sys.argv[1]) as f:p.read(f)\nprint(p.packages[0]['CPV'],p.packages[0]['BUILD_ID'])\n"
	command := exec.Command(python, "-c", script, path)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("Portage rejected Arise Packages index: %v\n%s", err, output)
	}
	if string(output) != "app-test/pkg-1 7\n" {
		t.Fatalf("Portage Packages result = %q", output)
	}
}

func TestPackagesIndexEncodeParseProperty(t *testing.T) {
	for count := 1; count <= 64; count++ {
		index := &PackagesIndex{Header: map[string]string{"VERSION": "0"}}
		for build := count; build >= 1; build-- {
			index.Packages = append(index.Packages, PackageIndexEntry{
				"CPV":      "app-test/pkg-" + strconv.Itoa(build),
				"PATH":     "app-test/pkg/pkg-" + strconv.Itoa(build) + ".gpkg.tar",
				"BUILD_ID": strconv.Itoa(build),
			})
		}
		encoded, err := index.Encode(time.Unix(1_700_000_000, 0))
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := ParsePackagesIndex(bytes.NewReader(encoded))
		if err != nil {
			t.Fatal(err)
		}
		if len(parsed.Packages) != count {
			t.Fatalf("count %d round trip produced %d entries", count, len(parsed.Packages))
		}
	}
}

func TestPackagesIndexBuildOrder(t *testing.T) {
	index := &PackagesIndex{Packages: []PackageIndexEntry{
		{"CPV": "cat/pkg-1", "PATH": "cat/pkg-1-10.gpkg.tar", "BUILD_ID": "10"},
		{"CPV": "cat/pkg-1", "PATH": "cat/pkg-1-9.gpkg.tar", "BUILD_ID": "9"},
	}}
	data, err := index.Encode(time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParsePackagesIndex(bytes.NewReader(data))
	if err != nil || len(got.Packages) != 2 || got.Packages[0]["BUILD_ID"] != "9" {
		t.Fatalf("index: %s %v", data, err)
	}
}

func TestPortageCompactIndexDefaults(t *testing.T) {
	const header = "VERSION: 0\nPACKAGES: 1\nREPO: gentoo\nCHOST: x86_64-pc-linux-gnu\n\n"
	const record = "CPV: sys-apps/which-2.23\nPATH: sys-apps/which/which-2.23-6.gpkg.tar\nSIZE: 51200\n"
	for _, extra := range []string{"", "REPO: overlay\nSLOT: 1/2\nEAPI: 8\n", "SLOT: \n", "REPO: a\nrepository: b\n"} {
		index, err := ParsePackagesIndex(strings.NewReader(header + record + extra))
		switch extra {
		case "":
			if err != nil || index.Packages[0]["SLOT"] != "0" || index.Packages[0]["repository"] != "gentoo" || index.Packages[0]["EAPI"] != "0" {
				t.Fatalf("defaults: %v %v", index, err)
			}
		case "REPO: overlay\nSLOT: 1/2\nEAPI: 8\n":
			if err != nil || index.Packages[0]["repository"] != "overlay" || index.Packages[0]["SLOT"] != "1/2" {
				t.Fatalf("override: %v %v", index, err)
			}
		default:
			if err == nil {
				t.Errorf("accepted %q", extra)
			}
		}
	}
}
func TestCancelledPublicationKeepsIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Packages")
	idx := &PackagesIndex{Packages: []PackageIndexEntry{{"CPV": "cat/tool-1", "PATH": "cat/tool-1.gpkg.tar"}}}
	if err := WritePackagesIndex(path, idx, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := WritePackagesIndexContext(ctx, path, &PackagesIndex{}, time.Unix(2, 0)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	old, err := ReadPackagesIndex(path)
	if err != nil || len(old.Packages) != 1 || old.Packages[0]["CPV"] != "cat/tool-1" {
		t.Fatalf("index lost: %v %v", old, err)
	}
	if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
		t.Fatalf("unexpected files %v %v", files, err)
	}
}
