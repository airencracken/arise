package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func captureInfoOutput(t *testing.T, operation func() int) (string, int) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdout
	os.Stdout = writer
	code := operation()
	_ = writer.Close()
	os.Stdout = previous
	data, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	return string(data), code
}

func TestInfoRepositoryAndAssetQueriesUseExplicitConfigRoot(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "etc", "portage")
	repository := filepath.Join(root, "repos", "gentoo")
	for _, directory := range []string{
		filepath.Join(config, "repos.conf"), filepath.Join(repository, "profiles"),
		filepath.Join(repository, "eclass"), filepath.Join(repository, "licenses"),
	} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(config, "repos.conf", "gentoo.conf"), []byte("[gentoo]\nlocation = "+repository+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repository, "profiles", "repo_name"), []byte("gentoo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repository, "eclass", "tool.eclass"), []byte("# fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repository, "licenses", "MIT"), []byte("fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	previous := *portageConfigRoot
	*portageConfigRoot = config
	t.Cleanup(func() { *portageConfigRoot = previous })

	output, code := captureInfoOutput(t, func() int { return runInfoRepoPaths([]string{"gentoo"}) })
	if code != 0 || strings.TrimSpace(output) != repository {
		t.Fatalf("repo path = %q, code %d", output, code)
	}
	output, code = captureInfoOutput(t, func() int { return runInfoAssetPaths("eclass", []string{"gentoo", "tool"}) })
	if code != 0 || strings.TrimSpace(output) != filepath.Join(repository, "eclass", "tool.eclass") {
		t.Fatalf("eclass path = %q, code %d", output, code)
	}
	output, code = captureInfoOutput(t, func() int { return runInfoAssetPaths("license", []string{"gentoo", "MIT"}) })
	if code != 0 || strings.TrimSpace(output) != filepath.Join(repository, "licenses", "MIT") {
		t.Fatalf("license path = %q, code %d", output, code)
	}
}

func TestInfoColorsAreDeterministicAndRejectOperands(t *testing.T) {
	output, code := captureInfoOutput(t, func() int { return runInfoColors(nil) })
	if code != 0 || !strings.Contains(output, "bad=\"\\x1b[91m\"") || !strings.Contains(output, "normal=\"\\x1b[0m\"") {
		t.Fatalf("colors = %q, code %d", output, code)
	}
	if code := runInfoColors([]string{"unexpected"}); code != 2 {
		t.Fatalf("colors accepted operand with code %d", code)
	}
}

func TestInfoValuesSupportsBatchAndWildcardInterop(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "etc", "portage")
	if err := os.MkdirAll(config, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "make.conf"), []byte("CUSTOM_ONE=one\nCUSTOM_TWO=two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	previous := *portageConfigRoot
	*portageConfigRoot = config
	t.Cleanup(func() { *portageConfigRoot = previous })
	output, code := captureInfoOutput(t, func() int { return runInfoValues([]string{"CUSTOM_*"}) })
	if code != 0 || output != "CUSTOM_ONE=one\nCUSTOM_TWO=two\n" {
		t.Fatalf("wildcard values = %q, code %d", output, code)
	}
}

func TestBinaryMetadataInspectsSelectedBuildAtomically(t *testing.T) {
	oldDir, oldRoot := *binpkgDir, *portageConfigRoot
	*binpkgDir, *portageConfigRoot = t.TempDir(), t.TempDir()
	t.Cleanup(func() { *binpkgDir, *portageConfigRoot = oldDir, oldRoot })
	data := "PACKAGES: 2\nCHOST: x86_64-pc-linux-gnu\n\nCPV: cat/lib-1\nPATH: cat/lib-1.gpkg.tar\nrepository: gentoo\nBUILD_ID: 8\nSIZE: 123\nUSE: ssl\n\nCPV: cat/lib-2\nPATH: cat/lib-2.gpkg.tar\nBUILD_ID: 9\nUSE: -ssl\n"
	if err := os.WriteFile(filepath.Join(*binpkgDir, "Packages"), []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	run := func(keys string) (string, int) {
		return captureInfoOutput(t, func() int {
			return runMetadataQuery([]string{"--metadata=" + keys, "--type=binary", "cat/lib[ssl]"}, "")
		})
	}
	if got, code := run("CPV,BUILD_ID,repository,USE,CHOST,PATH,SIZE"); code != 0 || got != "cat/lib-1\n8\ngentoo\nssl\nx86_64-pc-linux-gnu\ncat/lib-1.gpkg.tar\n123\n" {
		t.Errorf("unexpected binary metadata %q, code %d", got, code)
	}
	previous := *jsonOutput
	defer func() { *jsonOutput = previous }()
	*jsonOutput = true
	rows := machineRows(t, "query", "metadata", 0, func() int {
		return runMetadataQuery([]string{"--metadata=CPV,BUILD_ID", "--type=binary", "cat/lib[ssl]"}, "")
	})
	if len(rows) != 2 || rows[1]["name"] != "BUILD_ID" || rows[1]["value"] != "8" {
		t.Fatal(rows)
	}
	*jsonOutput = false
	if got, code := run("SLOT,BAD_KEY"); code != 2 || got != "" {
		t.Errorf("partial metadata %q, code %d", got, code)
	}
}
