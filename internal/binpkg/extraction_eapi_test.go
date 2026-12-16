package binpkg

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPMSExtractionEAPI(t *testing.T) {
	var payload bytes.Buffer
	tw := tar.NewWriter(&payload)
	if err := tw.WriteHeader(&tar.Header{Name: "probe", Mode: 0644, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	for _, api := range []string{"7", "8", "9"} {
		for _, format := range []string{"standard", "legacy"} {
			t.Run(api+"/"+format, func(t *testing.T) {
				levels := []string{"0" + api, "10", "", api + " ", api}
				if format == "legacy" {
					levels = append(levels, "10\nEAPI="+api)
				}
				for _, level := range levels {
					var trailer []byte
					if format == "standard" {
						trailer = buildXPAKMetadata(map[string]string{"CATEGORY": "cat", "PF": "probe-1", "EAPI": level})
					} else {
						meta := "CATEGORY=cat\nPF=probe-1\nEAPI=" + level + "\n"
						trailer = []byte(meta + xpakMagic + "\n" + offsetToStr(len(meta)+len(xpakMagic)+1) + "\n")
					}
					dir := t.TempDir()
					path := filepath.Join(dir, "fixture.tar")
					if err := os.WriteFile(path, append(payload.Bytes(), trailer...), 0644); err != nil {
						t.Fatal(err)
					}
					dest := filepath.Join(dir, "out")
					if err := os.Mkdir(dest, 0755); err != nil {
						t.Fatal(err)
					}
					_, metadataErr := ReadMetadata(t.Context(), path)
					extractErr := Extract(t.Context(), path, dest)
					for _, err := range []error{metadataErr, extractErr} {
						if (err == nil) != (level == api) || err != nil && !strings.Contains(err.Error(), "EAPI") {
							t.Errorf("EAPI %q: %v", level, err)
						}
					}
					if _, err := os.Stat(filepath.Join(dest, "probe")); (level == api && err != nil) || (level != api && !os.IsNotExist(err)) {
						t.Errorf("payload for %q: %v", level, err)
					}
				}
			})
		}
	}
}
