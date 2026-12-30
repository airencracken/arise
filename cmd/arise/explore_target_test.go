package main

import "testing"

func TestExploreTargetScope(t *testing.T) {
	for _, s := range []string{"@system", "@world", "@my-tools"} {
		if target, err := explorePackage(s); err != nil || target != s {
			t.Errorf("target %q: %s %v", s, target, err)
		}
	}
	for _, target := range []string{"cat/tool", "cat/tool:2", "cat/tool::overlay", "=cat/tool-1.2-r1", "=cat/tool-1.2-r1::overlay"} {
		if cp, err := explorePackage(target); err != nil || cp != "cat/tool" {
			t.Errorf("%s: %q %v", target, cp, err)
		}
	}
	for _, target := range []string{"--help", "@../bad", "@", "@file/path", "cat/tool-1", "!cat/tool", ">cat/tool-1", "=cat/tool-1*", "cat/tool[extra]", "cat/tool\ncat/other"} {
		if _, err := explorePackage(target); err == nil {
			t.Errorf("unexpected constraint %q", target)
		}
	}
}
