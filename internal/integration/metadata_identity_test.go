package integration

import "testing"

func TestPortageMetadataEAPIIdentity(t *testing.T) {
	for _, id := range []string{"7", "08", "9 ", " Custom-2", "future\tname", "a=b", ""} {
		got := parsePortageMetadata("EAPI=" + id + "\nSLOT= 0 \n")
		if value, present := got["EAPI"]; !present || value != id || got["SLOT"] != "0" {
			t.Errorf("input %q, got %#v", id, got)
		}
	}
}
