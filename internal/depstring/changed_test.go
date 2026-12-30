package depstring

import "testing"

func TestChangedNestedAlternatives(t *testing.T) {
	const stored = "|| ( cat/a cat/b cat/c )"
	const recipe = "|| ( cat/a ssl? ( || ( cat/b cat/c ) debug? ( cat/d ) ) )"
	flags := map[string]bool{"ssl": true}
	if changed, err := Changed(stored, recipe, flags); err != nil || changed {
		t.Fatalf("inactive sibling left an artificial choice group: %v %v", changed, err)
	}
	flags["debug"] = true
	if changed, err := Changed("|| ( cat/a cat/b cat/c cat/d )", recipe, flags); err != nil || !changed {
		t.Fatalf("lost a conjunction inside a choice: %v %v", changed, err)
	}
	if changed, err := Changed("|| ( cat/a ( || ( cat/b cat/c ) cat/d ) )", recipe, flags); err != nil || changed {
		t.Fatalf("active conjunction should be equivalent: %v %v", changed, err)
	}
}
