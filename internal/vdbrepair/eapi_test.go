package vdbrepair

import (
	"crypto/md5"
	"fmt"
	"strings"
	"testing"
)

// Identical copies and a correct cache digest do not establish that this
// version's source can supply metadata for the installed EAPI.
func TestPMSRepairHeader(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			r := fixture(t, true)
			put(t, r.VDB, cpv+"/EAPI", api+"\n")
			setHeader := func(header string) {
				t.Helper()
				source := "# fixture\nEAPI='" + header + "'\nRDEPEND=\"${DEPEND}\"\n"
				put(t, r.VDB, cpv+"/pkg-1.ebuild", source)
				put(t, r.Repo, "cat/pkg/pkg-1.ebuild", source)
				put(t, r.Repo, "metadata/md5-cache/"+cpv, fmt.Sprintf("EAPI=%s\nSLOT=1/2\nRDEPEND=cat/lib:2=\n_md5_=%x\n", api, md5.Sum([]byte(source))))
			}
			setHeader(api)
			approved, err := Plan(t.Context(), r)
			if err != nil || len(approved.Actions) != 1 || approved.PlanSHA256 == "" {
				t.Fatalf("valid source: %+v %v", approved, err)
			}
			other := map[string]string{"7": "8", "8": "9", "9": "7"}
			for _, header := range []string{"0" + api, "10", other[api]} {
				setHeader(header)
				doc, err := Plan(t.Context(), r)
				if err == nil || !strings.Contains(err.Error(), "EAPI") || doc.PlanSHA256 != "" {
					t.Errorf("repair accepted header %q as %q: plan %q, err %v", header, api, doc.PlanSHA256, err)
				}
				if err := Apply(t.Context(), r, approved.PlanSHA256); err == nil || !strings.Contains(err.Error(), "EAPI") {
					t.Errorf("revalidation after header changed to %q: %v", header, err)
				}
				expect(t, r.VDB, cpv+"/RDEPEND", broken)
			}
		})
	}
}
