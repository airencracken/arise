package metadata

import "testing"

func TestBuildDeclarationOrder(t *testing.T) {
	for _, key := range []string{"INHERITED", "DEFINED_PHASES"} {
		if SourceFieldChanged("9", key, "one two", "two one") || !SourceFieldChanged("9", key, "one two", "one") {
			t.Errorf("%s should allow reordering but detect removal", key)
		}
	}
	if !SourceFieldChanged("9", "HOMEPAGE", "https://a.invalid https://b.invalid", "https://b.invalid https://a.invalid") {
		t.Fatal("homepage order changed")
	}
}
