package githistory

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
)

func TestLiteralMetadata(t *testing.T) {
	raw, err := literalMetadata([]byte("# test\nEAPI=8\nSLOT='0'\nDEPEND=\">=cat/tool-1\"\n"))
	if err != nil || string(raw) != "EAPI=8\nSLOT=0\nDEPEND=>=cat/tool-1\n" {
		t.Fatal(string(raw), err)
	}
	for _, line := range []string{
		"inherit tool", "RDEPEND=\"$DEPEND\"", "RDEPEND=$(helper)", "SLOT=0; true",
		"src_install() { :; }", "DEPEND=\"cat/a \\\ncat/b\"", "BDEPEND=`helper`", "export SLOT=0",
	} {
		if _, err := literalMetadata([]byte("EAPI=8\n" + line)); err == nil {
			t.Errorf("accepted %q without cache", line)
		}
	}
}

func TestCheckFilesHonorsUSE(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "src.tar")
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	recipe := Recipe{
		Record:   &metadata.PackageMetadata{EAPI: "8", SRC_URI: "doc? ( https://example.org/src.tar )"},
		manifest: []byte(fmt.Sprintf("DIST src.tar 4 SHA256 %x\n", sha256.Sum256([]byte("data")))),
	}
	for _, enabled := range []bool{false, true, false} {
		pin, err := recipe.CheckFiles(t.Context(), dir, map[string]bool{"doc": enabled})
		if err != nil || (strings.Join(pin.Distfiles, "") == "src.tar") != enabled {
			t.Fatal(pin, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := recipe.CheckFiles(ctx, dir, map[string]bool{"doc": true}); err != context.Canceled {
		t.Fatal(err)
	}
	recipe.manifest = nil
	if _, err := recipe.CheckFiles(t.Context(), dir, map[string]bool{"doc": true}); err == nil {
		t.Fatal("accepted an unmanifested local file")
	}
}
