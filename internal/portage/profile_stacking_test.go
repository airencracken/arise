package portage

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/gentooling"
)

// The same two profiles go through both configuration and inspection APIs.
// Snapshot the values while reading make.defaults so a late cleanup pass
// cannot conceal an incorrect substitution.
func TestPMSProfileStacking(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			config, base, leaf := profileInspectionFixture(t)
			for _, dir := range []string{base, leaf} {
				writeProfileFixture(t, filepath.Join(dir, "eapi"), api+"\n")
			}
			var parent, child strings.Builder
			want := map[string]string{"ORDINARY": "child", "EARLY": "parent", "DELAYED": "two three", "PLAIN": "en"}
			for _, name := range []string{"USE", "USE_EXPAND", "USE_EXPAND_HIDDEN", "USE_EXPAND_IMPLICIT", "USE_EXPAND_UNPREFIXED", "IUSE_IMPLICIT", "ENV_UNSET", "CONFIG_PROTECT", "CONFIG_PROTECT_MASK"} {
				a, b, c := "A", "B", "C"
				switch name {
				case "USE", "IUSE_IMPLICIT":
					a, b, c = "a", "b", "c"
				case "CONFIG_PROTECT", "CONFIG_PROTECT_MASK":
					a, b, c = "/a", "/b", "/c"
				case "USE_EXPAND_UNPREFIXED":
					a, b, c = "OLD", "ARCH", "PLAIN"
				}
				fmt.Fprintf(&parent, "%s=\"-* %s\t%s\"\n", name, a, b)
				fmt.Fprintf(&child, "%s=\"-%s %s\"\nSNAP_%s=\"$%s\"\n", name, a, c, name, name)
				want["SNAP_"+name] = b + " " + c
			}
			parent.WriteString("ARCH=\"amd64\"\nORDINARY=\"parent\"\nLATE=\"one two\"\nPLAIN=\"de nl\"\n")
			child.WriteString(`EARLY="${ORDINARY}"
ORDINARY="child"
LATE="-one three"
USE_EXPAND="LATE"
DELAYED="${LATE}"
PLAIN="fr -* en"
`)
			writeProfileFixture(t, filepath.Join(base, "make.defaults"), parent.String())
			writeProfileFixture(t, filepath.Join(leaf, "make.defaults"), child.String())
			checkProfileReaders(t, config, want)
		})
	}
}

func checkProfileReaders(t *testing.T, config string, want map[string]string) {
	t.Helper()
	cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	report, err := InspectProfile(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	paths := gentooling.SystemPaths{Root: "/", ActiveProfile: filepath.Join(config, "make.profile"), ReposConf: filepath.Join(config, "repos.conf")}
	shared, err := gentooling.ReadEffectiveConfig(t.Context(), paths, gentooling.ConfigOptions{})
	if err != nil {
		t.Fatal(err)
	}
	inspection, err := gentooling.InspectProfile(t.Context(), paths, "active")
	if err != nil {
		t.Fatal(err)
	}
	for key, expected := range want {
		for reader, got := range map[string]string{"arise": cfg.MakeConf[key], "inspect": reportDefault(t, report, key).Value, "gentooling": shared.Variables[key], "shared inspection": inspection.Config.Variables[key]} {
			actual, tokens := strings.Fields(got), strings.Fields(expected)
			slices.Sort(actual)
			slices.Sort(tokens)
			if !slices.Equal(actual, tokens) {
				t.Errorf("%s %s = %q, want %q", reader, key, got, expected)
			}
		}
	}
}
