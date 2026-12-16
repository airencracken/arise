package portage

import (
	"path/filepath"
	"strings"
	"testing"
)

// Encode each of the four steps of PMS algorithm 5.1 in two bits.
// A global file can contain both lines, and a package line can contain
// both tokens. In each case the positive occurrence takes precedence.
func writeRestrictionLayer(t *testing.T, dir string, pattern int) *profileLayer {
	t.Helper()
	for pos, stem := range []string{"use.", "use.stable.", "package.use.", "package.use.stable."} {
		for _, kind := range []string{"mask", "force"} {
			// Each possible pattern occurs once in each role. Pair complementary
			// inputs to exercise collisions without taking their Cartesian product.
			bits := pattern
			if kind == "force" {
				bits ^= 0xff
			}
			flags := []string{"", "flag", "-flag", "flag -flag"}[(bits>>(2*pos))&3]
			if pos < 2 {
				flags = strings.ReplaceAll(flags, " ", "\n")
			} else if flags != "" {
				flags = "=cat/pkg-1 " + flags
			}
			writeProfileFixture(t, filepath.Join(dir, stem+kind), flags+"\n")
		}
	}
	layer, err := readProfileLayer(dir, "0")
	if err != nil {
		t.Fatal(err)
	}
	return layer
}

func referenceRestriction(pattern int, stable, matching bool) bool {
	// Find the last applicable decision, independently of the compiled rules.
	for step := 7; step >= 0; step-- {
		if step%2 != 0 && !stable || step%4 >= 2 && !matching {
			continue
		}
		switch (pattern >> (2 * step)) & 3 {
		case 1, 3:
			return true
		case 2:
			return false
		}
	}
	return false
}

func TestPMSProfileDecisionTable(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			var layers [256]*profileLayer
			dir := t.TempDir()
			writeProfileFixture(t, filepath.Join(dir, "eapi"), api+"\n")
			for i := range layers {
				layers[i] = writeRestrictionLayer(t, dir, i)
			}
			for pattern := 0; pattern <= 0xffff; pattern++ {
				cfg := new(Config)
				cfg.applyProfilePolicy([]*profileLayer{layers[pattern&0xff], layers[pattern>>8]})
				for _, stable := range []bool{false, true} {
					for _, cpv := range []string{"cat/pkg-1", "cat/pkg-2"} {
						matching := cpv == "cat/pkg-1"
						mask := referenceRestriction(pattern, stable, matching)
						force := referenceRestriction(pattern^0xffff, stable, matching)
						gotMask := cfg.UseMaskedFor(cpv, "0", "gentoo", "flag", stable)
						gotForce := cfg.UseForcedFor(cpv, "0", "gentoo", "flag", stable)
						enabled := cfg.EffectiveUseForStability(cpv, "0", "gentoo", stable)["flag"]
						if gotMask != mask || gotForce != force || enabled != (force && !mask) {
							t.Fatalf("mask pattern %04x, %s stable=%t: got mask=%t force=%t enabled=%t, want %t %t %t", pattern, cpv, stable, gotMask, gotForce, enabled, mask, force, force && !mask)
						}
					}
				}
			}
		})
	}
}
