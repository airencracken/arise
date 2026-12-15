package atom

import (
	"fmt"
	"strconv"
	"strings"
)

type parser struct {
	input string
	pos   int
}

func (p *parser) peek() byte {
	if p.pos >= len(p.input) {
		return 0
	}
	return p.input[p.pos]
}

func (p *parser) advance() byte {
	if p.pos >= len(p.input) {
		return 0
	}
	b := p.input[p.pos]
	p.pos++
	return b
}

func (p *parser) parse() (*Atom, error) {
	a := &Atom{}

	op, n := parseOp(p.input)
	if op != OpNone {
		a.Op = op
		p.pos += n
	}

	if p.peek() == '!' {
		return nil, fmt.Errorf("blocker prefix belongs to a dependency expression, not an atom")
	}

	end := strings.IndexAny(p.input[p.pos:], ":[")
	if end == -1 {
		end = len(p.input) - p.pos
	}
	raw, glob := strings.CutSuffix(p.input[p.pos:p.pos+end], "*")
	p.pos += end
	var version Version
	cat, pn, pvr, err := splitCPV(raw, &version)
	if err != nil {
		return nil, err
	}
	a.Category, a.Package = cat, pn
	if glob {
		if a.Op != OpEq || pvr == "" {
			return nil, fmt.Errorf("version wildcard requires the = operator and a version")
		}
		a.Op = OpEqGlob
		version.Raw = p.input[p.pos-len(pvr)-1 : p.pos]
	}
	if pvr != "" {
		a.Version = &version
	} else if a.Op != OpNone {
		return nil, fmt.Errorf("operator %q requires a version", a.Op)
	}

	if p.peek() == ':' && !strings.HasPrefix(p.input[p.pos:], "::") {
		p.advance()
		if err := p.parseSlot(a); err != nil {
			return nil, fmt.Errorf("slot: %w", err)
		}
	}
	if strings.HasPrefix(p.input[p.pos:], "::") {
		p.pos += 2
		a.Repo = p.parseRepo()
		if a.Repo == "" {
			return nil, fmt.Errorf("invalid or empty repository")
		}
	}

	if p.peek() == '[' {
		p.advance()
		flags, err := p.parseUseFlags()
		if err != nil {
			return nil, fmt.Errorf("use flags: %w", err)
		}
		a.UseFlags = flags
	}
	if p.peek() != 0 {
		return nil, fmt.Errorf("unexpected trailing input %q at position %d", p.input[p.pos:], p.pos+1)
	}

	return a, nil
}

// SplitCPV validates a bare category/package or category/package-version.
// Repository metadata must never interpret dependency operators as names.
func SplitCPV(raw string) (category, pn, pvr string, err error) {
	return splitCPV(raw, nil)
}

func splitCPV(raw string, v *Version) (category, pn, pvr string, err error) {
	cat, pf, ok := strings.Cut(raw, "/")
	if !ok || !ValidCategoryName(cat) {
		return "", "", "", fmt.Errorf("expected category/package form with a valid category")
	}
	pn, pvr, err = splitPF(pf, v)
	if err != nil {
		return "", "", "", err
	}
	return cat, pn, pvr, nil
}

// SplitPF separates a package name and optional version in an ebuild stem.
func SplitPF(pf string) (pn, pvr string, err error) {
	return splitPF(pf, nil)
}

func splitPF(pf string, v *Version) (pn, pvr string, err error) {
	pn = pf
	if dash := versionBoundary(pf, v); dash >= 0 {
		pn, pvr = pf[:dash], pf[dash+1:]
		if versionBoundary(pn, nil) >= 0 {
			return "", "", fmt.Errorf("package name %q has a version-like suffix", pn)
		}
	}
	if pn == "" || !isAtomChar(pn[0]) {
		return "", "", fmt.Errorf("package name must begin with an ASCII letter, digit, or underscore")
	}
	for i := 1; i < len(pn); i++ {
		if b := pn[i]; !isAtomChar(b) && b != '-' && b != '+' {
			return "", "", fmt.Errorf("invalid character %q in package name at position %d", b, i+1)
		}
	}
	return pn, pvr, nil
}

// Only the optional revision can contain a hyphen (PMS 3.2). Looking
// backwards avoids reparsing every suffix of names such as font-100dpi.
func versionBoundary(pf string, v *Version) int {
	dash := strings.LastIndexByte(pf, '-')
	if dash >= 0 && strings.HasPrefix(pf[dash:], "-r") {
		dash = strings.LastIndexByte(pf[:dash], '-')
	}
	if dash < 0 || !scanVersion(pf[dash+1:], v) {
		return -1
	}
	return dash
}

func takeDigits(s string) (digits, rest string) {
	i := 0
	for i < len(s) && isASCIIDigit(s[i]) {
		i++
	}
	return s[:i], s[i:]
}

// A nil destination validates the syntax without allocating components.
// Numbers and Revision are bounded convenience values. Compare and the
// ebuild environment always use the original, unbounded decimal strings.
func scanVersion(raw string, v *Version) bool {
	rest := raw
	for {
		digits, tail := takeDigits(rest)
		if digits == "" {
			return false
		}
		if v != nil {
			n, _ := strconv.ParseUint(digits, 10, strconv.IntSize-1)
			v.Numbers = append(v.Numbers, int(n))
		}
		rest = tail
		if len(rest) == 0 || rest[0] != '.' {
			break
		}
		rest = rest[1:]
	}
	if len(rest) > 0 && rest[0] >= 'a' && rest[0] <= 'z' {
		if v != nil {
			v.Letter = rest[:1]
		}
		rest = rest[1:]
	}
	for strings.HasPrefix(rest, "_") {
		i := 1
		for i < len(rest) && rest[i] >= 'a' && rest[i] <= 'z' {
			i++
		}
		kind := rest[:i]
		switch kind {
		case "_alpha", "_beta", "_pre", "_rc", "_p":
		default:
			return false
		}
		number, tail := takeDigits(rest[i:])
		if v != nil {
			v.Suffixes = append(v.Suffixes, kind)
			if number != "" {
				v.Suffixes = append(v.Suffixes, number)
			}
		}
		rest = tail
	}
	rev := -1
	if rest != "" {
		digits, ok := strings.CutPrefix(rest, "-r")
		if !ok || !isDigitString(digits) {
			return false
		}
		if v != nil {
			n, _ := strconv.ParseUint(digits, 10, strconv.IntSize-1)
			rev = int(n)
		}
	}
	if v != nil {
		v.Raw, v.Revision = raw, rev
	}
	return true
}

func (p *parser) parseSlot(a *Atom) error {
	// Check for slot operator first: := or :*
	b := p.peek()
	if b == '=' {
		a.SlotOp = SlotOpEq
		p.advance()
		// A leading operator is the complete slot dependency. A named slot
		// places its operator after the slot/subslot instead.
		if p.peek() == 0 || p.peek() == '[' || (p.peek() == ':' && p.pos+1 < len(p.input) && p.input[p.pos+1] == ':') {
			return nil
		}
		return fmt.Errorf("unexpected input after standalone := operator")
	} else if b == '*' {
		a.SlotOp = SlotOpStar
		p.advance()
		if p.peek() == 0 || p.peek() == '[' || (p.peek() == ':' && p.pos+1 < len(p.input) && p.input[p.pos+1] == ':') {
			return nil
		}
		return fmt.Errorf("unexpected input after standalone :* operator")
	}

	// Parse slot value
	start := p.pos
	for p.pos < len(p.input) {
		b := p.input[p.pos]
		if b == '/' || b == '[' || b == 0 {
			break
		}
		if b == ':' {
			if p.pos+1 < len(p.input) && p.input[p.pos+1] == ':' {
				break
			}
		}
		if b == '=' {
			a.SlotOp = SlotOpEq
			a.Slot = p.input[start:p.pos]
			p.pos++
			break
		}
		if b == '*' {
			return fmt.Errorf("the * slot operator cannot follow a named slot")
		}
		p.pos++
	}
	if a.Slot == "" && p.pos > start {
		a.Slot = p.input[start:p.pos]
	}
	if a.Slot == "" {
		return fmt.Errorf("empty slot")
	}
	if err := validateSlotPart("slot", a.Slot); err != nil {
		return err
	}

	// Parse subslot
	if p.peek() == '/' && a.SlotOp == SlotOpNone {
		p.advance() // skip '/'
		start = p.pos
		for p.pos < len(p.input) {
			b := p.input[p.pos]
			if b == '[' || b == 0 || b == ':' {
				break
			}
			if b == '=' {
				if p.pos == start {
					return fmt.Errorf("empty subslot before '=' operator")
				}
				a.SlotOp = SlotOpEq
				a.Subslot = p.input[start:p.pos]
				p.pos++
				break
			}
			if b == '*' {
				return fmt.Errorf("the * slot operator cannot follow a named subslot")
			}
			p.pos++
		}
		if a.Subslot == "" && p.pos > start {
			a.Subslot = p.input[start:p.pos]
		}
		if a.Subslot == "" {
			return fmt.Errorf("empty subslot")
		}
		if err := validateSlotPart("subslot", a.Subslot); err != nil {
			return err
		}
	}

	return nil
}

func (p *parser) parseRepo() string {
	start := p.pos
	for p.pos < len(p.input) {
		b := p.input[p.pos]
		if b == '[' || b == 0 || !isRepositoryChar(b) {
			break
		}
		p.pos++
	}
	repository := p.input[start:p.pos]
	if !ValidRepositoryName(repository) {
		return ""
	}
	return repository
}

func (p *parser) parseUseFlags() ([]UseFlag, error) {
	var flags []UseFlag
	defaults := make(map[string]*bool)
	expectFlag := true
	for p.pos < len(p.input) {
		b := p.input[p.pos]
		if b == ']' {
			if expectFlag {
				return nil, fmt.Errorf("empty USE dependency")
			}
			p.advance()
			return flags, nil
		}
		if b == ',' {
			if expectFlag {
				return nil, fmt.Errorf("empty USE dependency")
			}
			p.advance()
			expectFlag = true
			continue
		}
		flag, err := p.parseUseFlag()
		if err != nil {
			return nil, err
		}
		// PMS 8.3.4 requires all constraints to match, even when a
		// flag occurs more than once with different conditions. Portage
		// requires a consistent default for each repeated flag.
		if prev, ok := defaults[flag.Name]; ok && prev != flag.Default && (prev == nil || flag.Default == nil || *prev != *flag.Default) {
			return nil, fmt.Errorf("inconsistent defaults for USE dependency %q", flag.Name)
		}
		defaults[flag.Name] = flag.Default
		flags = append(flags, flag)
		expectFlag = false
	}
	return nil, fmt.Errorf("unterminated USE dependency list")
}

func (p *parser) parseUseFlag() (UseFlag, error) {
	start := p.pos
	for p.pos < len(p.input) {
		b := p.input[p.pos]
		if b == ',' || b == ']' || b == 0 {
			break
		}
		p.pos++
	}
	raw := p.input[start:p.pos]
	if raw == "" {
		return UseFlag{}, fmt.Errorf("empty use flag")
	}
	flag := UseFlag{Enabled: true}
	if strings.HasPrefix(raw, "!") {
		flag.Negated = true
		raw = raw[1:]
	} else if strings.HasPrefix(raw, "-") {
		flag.Enabled = false
		raw = raw[1:]
	}
	if strings.HasSuffix(raw, "?") {
		flag.Conditional = true
		raw = strings.TrimSuffix(raw, "?")
	} else if strings.HasSuffix(raw, "=") {
		flag.Equal = true
		raw = strings.TrimSuffix(raw, "=")
	}
	if strings.HasSuffix(raw, "(+)") || strings.HasSuffix(raw, "(-)") {
		value := strings.HasSuffix(raw, "(+)")
		flag.Default = &value
		raw = raw[:len(raw)-3]
	}
	if raw == "" {
		return UseFlag{}, fmt.Errorf("empty use flag")
	}
	for i := 0; i < len(raw); i++ {
		if !isASCIIAlnum(raw[i]) && (i == 0 || !strings.ContainsRune("+_@-", rune(raw[i]))) {
			return UseFlag{}, fmt.Errorf("invalid character %q in use flag at position %d", raw[i], start+i+1)
		}
	}
	if flag.Negated && !flag.Conditional && !flag.Equal {
		return UseFlag{}, fmt.Errorf("negated USE dependency %q requires ? or =", raw)
	}
	if !flag.Enabled && (flag.Conditional || flag.Equal) {
		return UseFlag{}, fmt.Errorf("disabled USE dependency %q cannot use ? or =", raw)
	}
	flag.Name = raw
	return flag, nil
}

func parseOp(input string) (Op, int) {
	if len(input) == 0 {
		return OpNone, 0
	}
	ops := []struct {
		s string
		o Op
	}{
		{"<=", OpLessEq},
		{">=", OpGtEq},
		{"<", OpLess},
		{">", OpGt},
		{"~", OpTilde},
		{"=", OpEq},
	}
	for _, o := range ops {
		if strings.HasPrefix(input, o.s) {
			return o.o, len(o.s)
		}
	}
	return OpNone, 0
}

func isASCIIAlnum(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

func isAtomChar(b byte) bool {
	return isASCIIAlnum(b) || b == '_'
}

// ValidCategoryName implements PMS 3.1.1 for both atoms and repository paths.
func ValidCategoryName(name string) bool {
	if name == "" || !isAtomChar(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isCategoryChar(name[i]) {
			return false
		}
	}
	return true
}

func isCategoryChar(b byte) bool {
	return isAtomChar(b) || b == '+' || b == '-' || b == '.'
}

func isSlotChar(b byte) bool {
	return isCategoryChar(b)
}

func isRepositoryChar(b byte) bool {
	return isAtomChar(b) || b == '-'
}

// ValidRepositoryName implements PMS 3.1.5, including its package-name rule.
func ValidRepositoryName(name string) bool {
	if name == "" || !isAtomChar(name[0]) || versionBoundary(name, nil) >= 0 {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isRepositoryChar(name[i]) {
			return false
		}
	}
	return true
}

// ValidateSlot checks an ebuild SLOT declaration. Operator syntax is
// allowed only in a dependency, never in the declaration itself.
func ValidateSlot(raw string) error {
	slot, subslot, explicit := strings.Cut(raw, "/")
	if err := validateSlotPart("SLOT", slot); err != nil {
		return err
	}
	if explicit {
		return validateSlotPart("subslot", subslot)
	}
	return nil
}

func validateSlotPart(label, value string) error {
	if value == "" || !isAtomChar(value[0]) {
		return fmt.Errorf("%s must begin with an ASCII letter, digit, or underscore", label)
	}
	for i := 1; i < len(value); i++ {
		if !isSlotChar(value[i]) {
			return fmt.Errorf("invalid character %q in %s", value[i], label)
		}
	}
	return nil
}
