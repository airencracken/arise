package atom

import (
	"cmp"
	"fmt"
	"strings"
)

type SlotOp string

const (
	SlotOpNone SlotOp = ""
	SlotOpEq   SlotOp = "="
	SlotOpStar SlotOp = "*"
)

type Op string

const (
	OpNone   Op = ""
	OpLess   Op = "<"
	OpLessEq Op = "<="
	OpEq     Op = "="
	OpEqGlob Op = "=*"
	OpTilde  Op = "~"
	OpGtEq   Op = ">="
	OpGt     Op = ">"
)

type Version struct {
	Raw      string
	Numbers  []int
	Letter   string
	Suffixes []string
	Revision int // -1 means no revision suffix
}

type Atom struct {
	Op       Op
	Category string
	Package  string
	Version  *Version
	Slot     string
	Subslot  string
	SlotOp   SlotOp
	Repo     string
	UseFlags []UseFlag
}

type UseFlag struct {
	Name        string
	Enabled     bool
	Conditional bool  // flag? or !flag?
	Equal       bool  // flag= or !flag=
	Negated     bool  // leading ! for conditional/equality operators
	Default     *bool // (+) or (-) when the target omits the flag from IUSE
}

// ParsePackageAtom parses an atom used as a package constraint. Parse remains
// intentionally capable of reading bare CPVs for repository/VDB identities;
// package constraints require an operator whenever a version is present.
func ParsePackageAtom(input string) (*Atom, error) {
	parsed, err := Parse(input)
	if err != nil {
		return nil, err
	}
	if parsed.Version != nil && parsed.Op == OpNone {
		return nil, fmt.Errorf("versioned package atoms require an operator")
	}
	return parsed, nil
}

func (a Atom) String() string {
	var b strings.Builder

	if a.Op != OpNone {
		if a.Op == OpEqGlob {
			b.WriteByte('=')
		} else {
			b.WriteString(string(a.Op))
		}
	}
	if a.Category != "" {
		b.WriteString(a.Category)
		b.WriteByte('/')
	}
	b.WriteString(a.Package)

	if a.Version != nil && a.Version.Raw != "" {
		b.WriteByte('-')
		b.WriteString(a.Version.Raw)
	}

	if a.Slot != "" || a.SlotOp != SlotOpNone {
		b.WriteByte(':')
		if a.Slot == "" {
			b.WriteString(string(a.SlotOp))
		} else {
			b.WriteString(a.Slot)
			if a.Subslot != "" {
				b.WriteByte('/')
				b.WriteString(a.Subslot)
			}
			if a.SlotOp != SlotOpNone {
				b.WriteString(string(a.SlotOp))
			}
		}
	}

	if a.Repo != "" {
		b.WriteString("::")
		b.WriteString(a.Repo)
	}

	if len(a.UseFlags) > 0 {
		b.WriteByte('[')
		for i, f := range a.UseFlags {
			if i > 0 {
				b.WriteByte(',')
			}
			if f.Negated {
				b.WriteByte('!')
			} else if !f.Enabled && !f.Conditional && !f.Equal {
				b.WriteByte('-')
			}
			b.WriteString(f.Name)
			if f.Default != nil {
				if *f.Default {
					b.WriteString("(+)")
				} else {
					b.WriteString("(-)")
				}
			}
			if f.Conditional {
				b.WriteByte('?')
			} else if f.Equal {
				b.WriteByte('=')
			}
		}
		b.WriteByte(']')
	}

	return b.String()
}

func (a Atom) CPV() string {
	var b strings.Builder
	b.WriteString(a.Category)
	b.WriteByte('/')
	b.WriteString(a.Package)
	if a.Version != nil && a.Version.Raw != "" {
		b.WriteByte('-')
		b.WriteString(a.Version.Raw)
	}
	return b.String()
}

func (a Atom) CP() string {
	return a.Category + "/" + a.Package
}

func (a Atom) Key() string {
	return a.CP()
}

func (v *Version) Compare(other *Version) int {
	if v == nil && other == nil {
		return 0
	}
	if v == nil {
		return -1
	}
	if other == nil {
		return 1
	}

	if order := v.compareBase(other, false); order != 0 {
		return order
	}
	_, a := SplitRevision(strings.TrimSuffix(v.Raw, "*"))
	_, b := SplitRevision(strings.TrimSuffix(other.Raw, "*"))
	return compareDigitStrings(strings.TrimPrefix(a, "r"), strings.TrimPrefix(b, "r"))
}

// SplitRevision returns PV and PR for a parsed PVR, preserving the
// spelling of explicit revisions in the ebuild environment (PMS 11).
func SplitRevision(pvr string) (pv, pr string) {
	if base, rev, ok := strings.Cut(pvr, "-"); ok {
		return base, rev
	}
	return pvr, "r0"
}

// In prefix mode stop as soon as all components specified by other
// have matched. A following letter or suffix still anchors the preceding
// components, so 1a* cannot match 1.0a.
func (v *Version) compareBase(other *Version, prefix bool) int {
	a, b := v.Raw, other.Raw
	for i := 0; i < min(len(v.Numbers), len(other.Numbers)); i++ {
		left, tailA := takeDigits(a)
		right, tailB := takeDigits(b)
		// PMS 3.3, algorithm 3.3 uses a fractional comparison if
		// either non-initial component has a leading zero.
		if i > 0 && (strings.HasPrefix(left, "0") || strings.HasPrefix(right, "0")) {
			if c := strings.Compare(strings.TrimRight(left, "0"), strings.TrimRight(right, "0")); c != 0 {
				return c
			}
		} else if c := compareDigitStrings(left, right); c != 0 {
			return c
		}
		a = strings.TrimPrefix(tailA, ".")
		b = strings.TrimPrefix(tailB, ".")
	}
	if prefix && len(v.Numbers) >= len(other.Numbers) && other.Letter == "" && len(other.Suffixes) == 0 {
		return 0
	}
	if c := cmp.Compare(len(v.Numbers), len(other.Numbers)); c != 0 {
		return c
	}
	if c := strings.Compare(v.Letter, other.Letter); c != 0 {
		return c
	}

	// PMS 3.3 compares each suffix together with its optional number.
	// Omitting the number is equivalent to zero even before another suffix.
	for a, b := v.Suffixes, other.Suffixes; len(a) != 0 || len(b) != 0; {
		if prefix && len(b) == 0 {
			return 0
		}
		left, ln, restA := nextSuffix(a)
		right, rn, restB := nextSuffix(b)
		if order := cmp.Compare(suffixOrder(left), suffixOrder(right)); order != 0 {
			return order
		}
		if prefix && len(restB) == 0 && rn == "" {
			return 0
		}
		if order := compareDigitStrings(ln, rn); order != 0 {
			return order
		}
		a, b = restA, restB
	}

	return 0
}

func nextSuffix(parts []string) (kind, number string, rest []string) {
	if len(parts) == 0 {
		return "", "", nil
	}
	if len(parts) > 1 && isDigitString(parts[1]) {
		return parts[0], parts[1], parts[2:]
	}
	return parts[0], "", parts[1:]
}

func isDigitString(value string) bool {
	if value == "" {
		return false
	}
	for i := range len(value) {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}

func compareDigitStrings(left, right string) int {
	left = strings.TrimLeft(left, "0")
	right = strings.TrimLeft(right, "0")
	if left == "" {
		left = "0"
	}
	if right == "" {
		right = "0"
	}
	if len(left) < len(right) {
		return -1
	}
	if len(left) > len(right) {
		return 1
	}
	if left < right {
		return -1
	}
	if left > right {
		return 1
	}
	return 0
}

func suffixOrder(s string) int {
	switch s {
	case "_alpha":
		return 0
	case "_beta":
		return 1
	case "_pre":
		return 2
	case "_rc":
		return 3
	case "":
		return 4
	default:
		if isPositiveSuffix(s) {
			return 5
		}
		return 6
	}
}

func isPositiveSuffix(s string) bool {
	return s == "_p"
}

func (v Version) String() string {
	return v.Raw
}

func Parse(raw string) (*Atom, error) {
	if raw == "" {
		return nil, fmt.Errorf("empty atom string")
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x21 || raw[i] > 0x7e {
			return nil, fmt.Errorf("invalid atom byte 0x%02x at position %d", raw[i], i+1)
		}
	}

	p := &parser{input: raw, pos: 0}
	atom, err := p.parse()
	if err != nil {
		return nil, fmt.Errorf("parsing atom %q: %w", raw, err)
	}
	return atom, nil
}

func ParseVersion(raw string) (*Version, error) {
	if raw == "" {
		return nil, fmt.Errorf("empty version string")
	}
	if strings.HasSuffix(raw, "*") {
		return nil, fmt.Errorf("wildcard requires an exact package atom")
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x21 || raw[i] > 0x7e {
			return nil, fmt.Errorf("invalid version byte 0x%02x at position %d", raw[i], i+1)
		}
	}
	var v Version
	if !scanVersion(raw, &v) {
		return nil, fmt.Errorf("invalid version %q", raw)
	}
	return &v, nil
}

// EffectiveSubslot returns the ABI subslot of a provider. An omitted subslot
// in a dependency constraint is still a wildcard and must be checked separately.
func EffectiveSubslot(slot, subslot string) string {
	if subslot == "" {
		return slot
	}
	return subslot
}
