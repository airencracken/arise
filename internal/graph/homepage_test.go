package graph

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/resolversnapshot"
)

func TestPMSHomepage(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			const url = "https://example.org/doc(1)?"
			cases := []struct {
				name, value string
				valid       bool
			}{
				{"plain", url + " https://second.invalid", true},
				{"guard", "off? ( !off? ( " + url + " ) )", api != "9"},
				{"undeclared", "off? ( !bad? ( " + url + " ) )", false},
				{"rename", url + " -> file", false},
				{"choice", "|| ( " + url + " )", false},
			}
			dir := t.TempDir()
			db, err := ingest.OpenDB(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var entries []*metadata.PackageMetadata
			for _, tc := range cases {
				m := makeMeta("cat", tc.name, "1", "", "", "")
				m.EAPI, m.IUSE, m.HOMEPAGE = api, "off", tc.value
				entries = append(entries, m)
			}
			ingestEntries(t, db, entries)
			for _, mode := range []string{"index", "snapshot"} {
				t.Run(mode, func(t *testing.T) {
					if mode == "snapshot" {
						if err := resolversnapshot.Write(db, dir, 1); err != nil {
							t.Fatal(err)
						}
					}
					nodes, err := LoadInstallSnapshot(db, nil)
					if err != nil {
						t.Fatal(err)
					}
					for _, tc := range cases {
						plan, err := resolve.Resolve(nodes.ToResolveGraph(), []string{"cat/" + tc.name}, resolve.DefaultResolveConfig())
						if tc.valid {
							if err != nil || !plan.Verified || len(plan.Install) != 1 {
								t.Errorf("%s valid homepage rejected: %v", tc.name, err)
							}
						} else if err == nil || !strings.Contains(err.Error(), "HOMEPAGE") {
							t.Errorf("%s expected HOMEPAGE error, got %v", tc.name, err)
						}
					}
				})
			}
		})
	}
}
