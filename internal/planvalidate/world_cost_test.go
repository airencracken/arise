package planvalidate

import (
	"reflect"
	"testing"
)

func TestWorldCosts(t *testing.T) {
	pkgs := []Package{
		{CPV: "cat/app-1", Dependencies: map[string]string{"RDEPEND": "cat/a cat/b cat/shared cat/system cat/kept cat/loop cat/external off? ( cat/inactive )", "BDEPEND": "cat/tool"}},
		{CPV: "cat/second-1", Dependencies: map[string]string{"RDEPEND": "cat/shared"}},
		{CPV: "cat/a-1", Dependencies: map[string]string{"DEPEND": "cat/leaf"}},
		{CPV: "cat/b-1", Dependencies: map[string]string{"PDEPEND": "cat/leaf"}},
		{CPV: "cat/loop-1", Dependencies: map[string]string{"RDEPEND": "cat/cycle"}},
		{CPV: "cat/cycle-1", Dependencies: map[string]string{"RDEPEND": "cat/loop"}},
		{CPV: "cat/shared-1", Dependencies: map[string]string{"RDEPEND": "cat/nested"}},
	}
	for _, name := range []string{"system", "kept", "tool", "leaf", "external", "inactive", "nested", "elf", "outside"} {
		pkgs = append(pkgs, Package{CPV: "cat/" + name + "-1"})
	}
	elf := map[string][]string{"cat/external-1": {"cat/outside-1"}, "cat/elf-1": {"cat/a-1"}, "cat/a-1": {"cat/app-1"}}
	got, err := WorldCosts(pkgs, []string{"cat/app", "cat/second", "cat/kept", "cat/system", "cat/inactive", "cat/external"}, []string{"cat/system"}, elf)
	want := map[string]WorldGroup{
		"cat/app-1":      {Direct: 8, Exclusive: []string{"cat/a-1", "cat/b-1", "cat/elf-1", "cat/leaf-1", "cat/tool-1"}},
		"cat/second-1":   {Direct: 1, Exclusive: []string{}},
		"cat/inactive-1": {Exclusive: []string{}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("groups = %#v, %v", got, err)
	}
}

func TestWorldCostsAlternativesAndSlots(t *testing.T) {
	pkgs := []Package{
		{CPV: "cat/app-1", Dependencies: map[string]string{"IDEPEND": "|| ( cat/first cat/second ) cat/lib"}},
		{CPV: "cat/first-1"}, {CPV: "cat/second-1"},
		{CPV: "cat/lib-1", Slot: "1"}, {CPV: "cat/lib-2", Slot: "2"},
	}
	got, err := WorldCosts(pkgs, []string{"cat/app", "cat/second", "cat/lib:1"}, []string{"cat/lib:2"}, nil)
	if err != nil || !reflect.DeepEqual(got, map[string]WorldGroup{"cat/app-1": {Direct: 4, Exclusive: []string{"cat/first-1"}}}) {
		t.Fatalf("groups = %#v, %v", got, err)
	}
	if _, err := WorldCosts(pkgs, []string{"@unknown"}, nil, nil); err == nil {
		t.Fatal("accepted unsupported selection")
	}
}
