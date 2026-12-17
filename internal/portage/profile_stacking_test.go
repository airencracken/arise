package portage

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/gentooling"
	"github.com/airencracken/gentooling/pmscheck"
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

func profileReaders(t *testing.T, config string) map[string]map[string]string {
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
	inspected := make(map[string]string)
	for _, item := range report.Defaults {
		inspected[item.Name] = item.Value
	}
	return map[string]map[string]string{"arise": cfg.MakeConf, "inspect": inspected, "gentooling": shared.Variables, "shared inspection": inspection.Config.Variables}
}

func checkProfileReaders(t *testing.T, config string, want map[string]string) {
	t.Helper()
	for reader, values := range profileReaders(t, config) {
		for key, expected := range want {
			got, ok := values[key]
			if !ok {
				t.Errorf("%s missing %s", reader, key)
			}
			actual, tokens := strings.Fields(got), strings.Fields(expected)
			slices.Sort(actual)
			slices.Sort(tokens)
			if !slices.Equal(actual, tokens) {
				t.Errorf("%s %s = %q, want %q", reader, key, got, expected)
			}
		}
	}
}

// Test the portable inputs as actual profiles. An empty substitution must
// still define OBSERVED. Read it before user policy can modify the target.
func TestPMSProfileCorpus(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range pmscheck.ProfileCases() {
				t.Run(tc.Name, func(t *testing.T) {
					config := writeCorpusStack(t, api, tc)
					for name, values := range profileReaders(t, config) {
						checkCorpusValue(t, name, values, tc, tc.Key)
						checkCorpusValue(t, name, values, tc, "OBSERVED")
					}
				})
			}
		})
	}
}

func writeCorpusStack(t *testing.T, api string, tc pmscheck.ProfileCase) string {
	t.Helper()
	config, base, leaf := profileInspectionFixture(t)
	previous := ""
	for i, layer := range tc.Layers {
		dir := base
		if i == len(tc.Layers)-1 {
			dir = leaf
		} else if i != 0 {
			dir = filepath.Join(filepath.Dir(base), fmt.Sprintf("layer%d", i))
			if err := os.Mkdir(dir, 0755); err != nil {
				t.Fatal(err)
			}
		}
		if i > 0 {
			writeProfileFixture(t, filepath.Join(dir, "parent"), "../"+previous+"\n")
		}
		previous = filepath.Base(dir)
		writeProfileFixture(t, filepath.Join(dir, "eapi"), api+"\n")
		name, value, _ := strings.Cut(layer, "=")
		text := fmt.Sprintf("%s=\"%s\"\n", name, value)
		if dir == leaf {
			text += "OBSERVED=\"$" + tc.Key + "\"\n"
		}
		writeProfileFixture(t, filepath.Join(dir, "make.defaults"), text)
	}
	return config
}

func checkCorpusValue(t *testing.T, reader string, values map[string]string, tc pmscheck.ProfileCase, key string) {
	t.Helper()
	value, ok := values[key]
	if !ok {
		t.Errorf("%s missing %s", reader, key)
		return
	}
	want := tc.Want
	if key == "USE" {
		// Policy records keep explicit disables and one decision per flag.
		// OBSERVED still tests the full token list, including repetitions.
		flags := strings.Fields(value)
		flags = slices.DeleteFunc(flags, func(s string) bool { return strings.HasPrefix(s, "-") })
		value = strings.Join(flags, " ")
		enabled := strings.Fields(want)
		slices.Sort(enabled)
		want = strings.Join(slices.Compact(enabled), " ")
	}
	if pmscheck.ProfileAnswer(tc.Literal, value) != pmscheck.ProfileAnswer(tc.Literal, want) {
		t.Errorf("%s %s got %q, want %q", reader, key, value, want)
	}
}

func TestPMSProfileSelfReference(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			config, base, leaf := profileInspectionFixture(t)
			for _, dir := range []string{base, leaf} {
				writeProfileFixture(t, filepath.Join(dir, "eapi"), api+"\n")
			}
			writeProfileFixture(t, filepath.Join(base, "make.defaults"), `ARCH="amd64"
USE="one -disabled"
IUSE_IMPLICIT="base"
`)
			writeProfileFixture(t, filepath.Join(leaf, "make.defaults"), `USE="${USE} xattr"
BEFORE="$USE"
USE="$USE -one split-usr"
AFTER="${USE}"
IUSE_IMPLICIT="$IUSE_IMPLICIT base"
SEEN="$IUSE_IMPLICIT"
`)
			checkProfileReaders(t, config, map[string]string{
				"BEFORE": "one xattr", "AFTER": "xattr split-usr",
				"USE": "-one -disabled xattr split-usr", "SEEN": "base base",
			})
		})
	}
}
