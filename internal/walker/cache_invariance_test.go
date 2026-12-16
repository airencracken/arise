package walker

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
)

func TestPMSCacheExpressions(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			treeFile(t, root, "profiles/repo_name", "test\n")
			treeFile(t, root, "profiles/categories", "cat\n")
			source := "EAPI=" + api + "\nSLOT=0\nDESCRIPTION=source\nIUSE=off\nRDEPEND=cat/runtime\n"
			treeFile(t, root, "cat/pkg/pkg-1.ebuild", source)
			header := "EAPI=" + api + "\nSLOT=0\nDESCRIPTION=cache\nIUSE=off\n_md5_=" + metadata.SourceDigest([]byte(source)) + "\n"
			for field, expr := range map[string]string{
				"BDEPEND": "cat/build:0/2=", "DEPEND": "off? ( cat/bad: )", "RDEPEND": "${DEPEND}", "PDEPEND": "cat/post:=",
				"IDEPEND": "|| ( cat/missing", "REQUIRED_USE": "off? ( ! )", "PROPERTIES": "|| ( live interactive )",
				"RESTRICT": "off? ( test", "SRC_URI": "https://example.org/name ->", "valid": "RDEPEND=off? ( cat/pkg:= )",
			} {
				t.Run(field, func(t *testing.T) {
					entry := field + "=" + expr
					want := "source"
					if field == "valid" {
						entry = expr
						want = "cache"
					}
					treeFile(t, root, "metadata/md5-cache/cat/pkg-1", header+entry+"\n")
					got, errs := indexedTree(t, []string{filepath.Join(root, "metadata/md5-cache")})
					if len(errs) > 0 || len(got) != 1 {
						t.Fatalf("records=%v errors=%v", got, errs)
					}
					if got[0].DESCRIPTION != want || want == "source" && got[0].RDEPEND != "cat/runtime" {
						t.Errorf("%s used %q metadata, RDEPEND %q", field, got[0].DESCRIPTION, got[0].RDEPEND)
					}
				})
			}
		})
	}
}

// A legacy cache has no ebuild or eclass digest. Check both the 22-line
// record and a bogus extra entry without using either as authoritative data.
func TestPMSCacheInvariance(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, mode := range []string{"unset", "empty", "inherited", "legacy", "cached", "unknown"} {
				t.Run(mode, func(t *testing.T) {
					root := t.TempDir()
					treeFile(t, root, "profiles/repo_name", "test\n")
					treeFile(t, root, "profiles/categories", "cat\n")
					source := "EAPI=" + api + "\nSLOT=0\nDESCRIPTION=test\nDEPEND=cat/build\nPROPERTIES=live\n"
					want := ""
					switch mode {
					case "empty":
						source += "RDEPEND=''\n"
					case "inherited":
						treeFile(t, root, "eclass/dep.eclass", "RDEPEND=cat/runtime\n")
						source += "inherit dep\n"
						want = "cat/runtime"
					case "legacy":
						fields := make([]string, 22)
						fields[0], fields[1], fields[2], fields[7], fields[14], fields[16] = "cat/stale", "cat/stale", "3", "stale", api, "-"
						for _, pf := range []string{"pkg-1", "pkg-9"} {
							treeFile(t, root, "metadata/cache/cat/"+pf, strings.Join(fields, "\n")+"\n")
						}
					case "cached", "unknown":
						raw := source + "_md5_=" + metadata.SourceDigest([]byte(source)) + "\n"
						if mode == "unknown" {
							raw += "X_FUTURE=cat/future\n"
						}
						treeFile(t, root, "metadata/md5-cache/cat/pkg-1", raw)
					}
					treeFile(t, root, "cat/pkg/pkg-1.ebuild", source)
					got, errs := indexedTree(t, []string{filepath.Join(root, "metadata/md5-cache")})
					if len(errs) > 0 || len(got) != 1 {
						t.Fatalf("records=%v errors=%v", got, errs)
					}
					m := got[0]
					cached := mode == "cached" || mode == "unknown"
					if m.CPV() != "cat/pkg-1" || m.EAPI != api || m.DEPEND != "cat/build" || m.RDEPEND != want || m.PROPERTIES != "live" || m.SLOT != "0" || (m.Unknown["_md5_"] != "") != cached {
						t.Errorf("inconsistent metadata: %+v", m)
					}
				})
			}
		})
	}
}
