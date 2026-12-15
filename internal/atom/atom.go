package atom

import (
	"cmp"
	"fmt"
	"strconv"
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
	Raw         string
	Numbers     []int
	Letter      string
	Suffixes    []string
	Revision    int // -1 means no revision suffix
	revisionRaw string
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

	vRawNumbers := rawNumberComponents(v.Raw)
	oRawNumbers := rawNumberComponents(other.Raw)
	maxN := len(v.Numbers)
	if len(other.Numbers) > maxN {
		maxN = len(other.Numbers)
	}
	for i := 0; i < maxN; i++ {
		vRaw, oRaw := "0", "0"
		if i < len(vRawNumbers) {
			vRaw = vRawNumbers[i]
		}
		if i < len(oRawNumbers) {
			oRaw = oRawNumbers[i]
		}
		// After the first component, PMS treats a component with a leading
		// zero as a decimal fraction. Preserve its textual precision: 1.01 is
		// older than 1.1, and 1.001 is older than 1.01.
		if i > 0 && i < len(vRawNumbers) && i < len(oRawNumbers) &&
			(strings.HasPrefix(vRawNumbers[i], "0") || strings.HasPrefix(oRawNumbers[i], "0")) {
			width := len(vRawNumbers[i])
			if len(oRawNumbers[i]) > width {
				width = len(oRawNumbers[i])
			}
			left := vRaw + strings.Repeat("0", width-len(vRaw))
			right := oRaw + strings.Repeat("0", width-len(oRaw))
			if left < right {
				return -1
			}
			if left > right {
				return 1
			}
			continue
		}
		if compared := compareDigitStrings(vRaw, oRaw); compared != 0 {
			return compared
		}
	}
	// PMS version components are significant even when an omitted component
	// would have the numeric value zero. Portage therefore orders 1.0 before
	// 1.0.0 instead of applying semver-style trailing-zero normalization.
	if len(v.Numbers) < len(other.Numbers) {
		return -1
	}
	if len(v.Numbers) > len(other.Numbers) {
		return 1
	}

	if v.Letter < other.Letter {
		return -1
	}
	if v.Letter > other.Letter {
		return 1
	}

	// PMS 3.3 compares each suffix together with its optional number.
	// Omitting the number is equivalent to zero even before another suffix.
	for a, b := v.Suffixes, other.Suffixes; len(a) != 0 || len(b) != 0; {
		left, ln, restA := nextSuffix(a)
		right, rn, restB := nextSuffix(b)
		if order := cmp.Compare(suffixOrder(left), suffixOrder(right)); order != 0 {
			return order
		}
		if order := compareDigitStrings(ln, rn); order != 0 {
			return order
		}
		a, b = restA, restB
	}

	vRevision := v.revisionRaw
	if vRevision == "" && v.Revision > 0 {
		vRevision = strconv.Itoa(v.Revision)
	}
	oRevision := other.revisionRaw
	if oRevision == "" && other.Revision > 0 {
		oRevision = strconv.Itoa(other.Revision)
	}
	if compared := compareDigitStrings(vRevision, oRevision); compared != 0 {
		return compared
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

func rawNumberComponents(raw string) []string {
	end := 0
	for end < len(raw) && (raw[end] == '.' || raw[end] >= '0' && raw[end] <= '9') {
		end++
	}
	if end == 0 {
		return nil
	}
	return strings.Split(raw[:end], ".")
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
	return parseVersionString(raw)
}

// EffectiveSubslot returns the ABI subslot of a provider. An omitted subslot
// in a dependency constraint is still a wildcard and must be checked separately.
func EffectiveSubslot(slot, subslot string) string {
	if subslot == "" {
		return slot
	}
	return subslot
}
