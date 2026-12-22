package resolve

import "fmt"

// Strictness selects which phase-ordering rules can reject a plan. It never
// relaxes the final state, USE and slot requirements, blockers, or a missing
// build dependency.
type Strictness string

const (
	// StrictnessPMS refuses any plan that cannot honor PMS 8.1 and 9.2 in
	// full. It is the zero value so that library callers and plans saved
	// before this setting existed keep the rules they were verified with.
	StrictnessPMS Strictness = "pms"
	// StrictnessPortage first looks for the same complete order. When a
	// cycle rules one out, it accepts what emerge does: a circular RDEPEND
	// in any supported EAPI, and a provider replaced before the old
	// consumer's removal hooks run. Unmerges and blockers are never relaxed.
	StrictnessPortage Strictness = "portage"
)

// ParseStrictness checks a user-supplied setting.
func ParseStrictness(value string) (Strictness, error) {
	switch s := Strictness(value); s {
	case StrictnessPMS, StrictnessPortage:
		return s, nil
	}
	return "", fmt.Errorf("expected portage or pms")
}

func (c *ResolveConfig) portageOrder() bool { return c.Strictness == StrictnessPortage }

// Recorded names the policy bound to a saved plan. Records without a policy
// predate the setting and used the PMS rules.
func (s Strictness) Recorded() string {
	if s == StrictnessPMS {
		return ""
	}
	return string(s)
}
