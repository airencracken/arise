package integration

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/gentooling/pmscheck"
)

func TestPMSMetadataCorpus(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range pmscheck.MetadataCases(api) {
				t.Run(tc.Name, func(t *testing.T) {
					root := t.TempDir()
					write := func(name, data string) {
						t.Helper()
						path := filepath.Join(root, name)
						if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(path, []byte(data), 0644); err != nil {
							t.Fatal(err)
						}
					}
					write("cat/probe/probe-1.ebuild", tc.Ebuild)
					for name, data := range tc.Eclasses {
						write("eclass/"+name+".eclass", data)
					}
					source := metadata.PackageMetadata{Category: "cat", Package: "probe", Version: "1", EAPI: api, Repository: "test", RepositoryPath: root}
					got, err := phaseproto.EvaluateMetadata(t.Context(), &source, []portage.RepoEntry{{Name: "test", Location: root}})
					if err != nil {
						t.Fatal(err)
					}
					for key, expected := range tc.Want {
						actual, want := strings.Fields(got.Unknown[key]), strings.Fields(expected)
						switch key {
						case "INHERITED", "IUSE", "DEFINED_PHASES":
							slices.Sort(actual)
							slices.Sort(want)
						}
						if !slices.Equal(actual, want) {
							t.Errorf("%s = %q, want %q", key, actual, want)
						}
					}
				})
			}
		})
	}
}
