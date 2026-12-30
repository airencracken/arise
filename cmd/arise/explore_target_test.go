package main

import "testing"

func TestExploreTargetScope(t *testing.T) {
	for _, target := range []string{"cat/tool", "cat/tool:2", "cat/tool::overlay", "=cat/tool-1.2-r1", "=cat/tool-1.2-r1::overlay"} {
		if cp, err := explorePackage(target); err != nil || cp != "cat/tool" {
			t.Errorf("%s: %q %v", target, cp, err)
		}
	}
	for _, target := range []string{"--help", "@system", "cat/tool-1", "!cat/tool", ">cat/tool-1", "=cat/tool-1*", "cat/tool[extra]", "cat/tool\ncat/other"} {
		if _, err := explorePackage(target); err == nil {
			t.Errorf("unexpected constraint %q", target)
		}
	}
}
