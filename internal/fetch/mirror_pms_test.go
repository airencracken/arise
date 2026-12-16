package fetch

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/distfiles"
	"github.com/airencracken/arise/internal/portage"
)

func TestPMSNamedMirrors(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"root", "path", "mixed", "gentoo", "missing", "restricted", "long"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				base := t.TempDir()
				child := filepath.Join(base, "overlay")
				parent := filepath.Join(base, "parent")
				for _, dir := range []string{parent, child} {
					if err := os.MkdirAll(filepath.Join(dir, "profiles"), 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, "profiles/eapi"), []byte(api+"\n"), 0644); err != nil {
						t.Fatal(err)
					}
				}
				source := "mirror://group/source.tar"
				decl := "group https://first.example/files/ https://second.example/files"
				want := []string{"https://first.example/files/source.tar", "https://second.example/files/source.tar"}
				cfg := FetchConfig{EAPI: api, DistfilesDir: t.TempDir(), RestrictMirrors: true}
				switch mode {
				case "path":
					source = "mirror://over/project/v%201/sub/source.tar?dl=1"
					want = []string{"https://second.example/custom/project/v%201/sub/source.tar?dl=1"}
				case "mixed":
					decl = "group ssh://unsupported.example/files https://second.example/files"
					want = want[1:]
				case "gentoo":
					source = "mirror://gentoo/source.tar"
					decl = "gentoo https://second.example/files"
					cfg.GentooMirrors = []string{"https://first.example/files"}
				case "missing":
					source = "mirror://absent/source.tar"
					want = nil
				case "restricted":
					cfg.ApplyRestrictions([]string{"fetch"})
					want = nil
				case "long":
					decl = "group" + strings.Repeat(" ", 65536) + "https://second.example/files"
					want = want[1:]
				}
				if err := os.WriteFile(filepath.Join(parent, "profiles/thirdpartymirrors"), []byte("# parent\n\n"+decl+"\nover https://unused.example\n"), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(child, "profiles/endpoints"), []byte("over\thttps://second.example/custom/"), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("endpoints", filepath.Join(child, "profiles/thirdpartymirrors")); err != nil {
					t.Fatal(err)
				}
				groups, err := RepositoryMirrors(child, "overlay", []portage.RepoEntry{{Name: "overlay", Location: child, Masters: []string{"parent"}}, {Name: "parent", Location: parent}})
				if err != nil {
					t.Fatal(err)
				}
				cfg.MirrorGroups = groups
				var requested []string
				client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					requested = append(requested, req.URL.String())
					body := "bad"
					if req.URL.Host == "second.example" {
						body = "yes"
					}
					return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
				})}
				artifact := testArtifact([]byte("yes"), source)
				_, err = (&Fetcher{Client: client}).Acquire(t.Context(), []distfiles.Artifact{artifact}, cfg)
				if (err == nil) != (want != nil) || !slices.Equal(requested, want) {
					t.Fatalf("want %v, requests %v, error %v", want, requested, err)
				}
				data, readErr := os.ReadFile(filepath.Join(cfg.DistfilesDir, artifact.Name))
				if want == nil && !os.IsNotExist(readErr) || want != nil && (readErr != nil || string(data) != "yes") {
					t.Fatalf("published %q %v", data, readErr)
				}
			})
		}
	}
}
