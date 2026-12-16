package ebuild

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/gentooling"
)

type Ebuild struct {
	EAPI          string
	Inherit       []string
	Variables     map[string]string
	RawPhases     map[string]string
	RawPhaseOrder []string
	FilePath      string
}

var defaultPhaseOrder = []string{
	"pkg_pretend", "pkg_setup",
	"src_unpack", "src_prepare", "src_configure",
	"src_compile", "src_test", "src_install",
	"pkg_preinst", "pkg_postinst", "pkg_prerm", "pkg_postrm",
}

var knownPhases = map[string]bool{
	"pkg_pretend": true, "pkg_setup": true,
	"src_unpack": true, "src_prepare": true,
	"src_configure": true, "src_compile": true,
	"src_test": true, "src_install": true,
	"pkg_preinst": true, "pkg_postinst": true,
	"pkg_prerm": true, "pkg_postrm": true,
	"pkg_config": true, "pkg_info": true,
	"pkg_nofetch": true,
}

// PhaseFunction accepts PMS DEFINED_PHASES names and full function
// names recorded by older Arise installations.
func PhaseFunction(name string) string {
	if knownPhases[name] {
		return name
	}
	if knownPhases["pkg_"+name] {
		return "pkg_" + name
	}
	if knownPhases["src_"+name] {
		return "src_" + name
	}
	return ""
}

func ParseEbuild(path string) (*Ebuild, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("ebuild: read %s: %w", path, err)
	}

	return ParseSource(path, string(data))
}

// ParseSource lets callers audit exactly the bytes they already read.
func ParseSource(path, source string) (eb *Ebuild, err error) {
	defer func() {
		if r := recover(); r != nil {
			eb = nil
			err = fmt.Errorf("ebuild: panic parsing %s: %v", path, r)
		}
	}()

	if strings.IndexByte(source, 0) >= 0 {
		return nil, fmt.Errorf("ebuild: %s contains null bytes", path)
	}

	logical := mergeContinuations(source)
	eb, err = parse(logical, path)
	if err == nil {
		eb.EAPI = HeaderEAPI(source)
	}
	return eb, err
}

func mergeContinuations(raw string) []string {
	rawLines := strings.Split(raw, "\n")
	var out []string
	var buf strings.Builder

	for i := 0; i < len(rawLines); i++ {
		line := rawLines[i]
		trimmed := strings.TrimRight(line, " \t")
		code := strings.TrimRight(stripShellComment(line), " \t")
		// A backslash inside a shell comment is inert. Treating it as a line
		// continuation can consume a following function-closing brace.
		if strings.HasSuffix(code, "\\") {
			buf.WriteString(strings.TrimSuffix(trimmed, "\\"))
			continue
		}
		if buf.Len() > 0 {
			buf.WriteString(line)
			out = append(out, buf.String())
			buf.Reset()
		} else {
			out = append(out, line)
		}
	}

	if buf.Len() > 0 {
		out = append(out, buf.String())
	}

	return out
}

type parser struct {
	lines          []string
	pos            int
	braceDepth     int
	condDepth      int
	inFunc         bool
	funcName       string
	funcLines      []string
	heredocEnd     string
	heredocTabs    bool
	pendingFunc    string
	pendingVarName string
	pendingVarBuf  []string
	ebuild         *Ebuild
}

func parse(lines []string, path string) (*Ebuild, error) {
	e := &Ebuild{
		Variables:     make(map[string]string),
		RawPhases:     make(map[string]string),
		RawPhaseOrder: make([]string, len(defaultPhaseOrder)),
		FilePath:      path,
	}
	copy(e.RawPhaseOrder, defaultPhaseOrder)

	p := &parser{
		lines:  lines,
		ebuild: e,
	}

	for p.pos < len(p.lines) {
		p.processLine()
	}

	if p.braceDepth > 0 {
		return nil, fmt.Errorf("ebuild: %s: missing %d closing brace(s)", path, p.braceDepth)
	}
	if p.inFunc {
		return nil, fmt.Errorf("ebuild: %s: unclosed phase function %q", path, p.funcName)
	}

	return e, nil
}

// ReadEAPI reads only through the first significant line. A headerless legacy
// recipe denotes EAPI 0. Never source a file to decide if it is usable.
func ReadEAPI(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("not a regular ebuild: %s", path)
	}
	return gentooling.ReadEbuildEAPI(f)
}

// HeaderEAPI reads the first physical statement before any shell processing
// (PMS 7.3.1). An absent, empty or malformed header denotes EAPI 0, which
// the static parser represents as the empty string.
func HeaderEAPI(source string) string {
	return gentooling.EbuildHeader(source)
}

func (p *parser) processLine() {
	line := p.lines[p.pos]
	trimmed := strings.TrimSpace(line)
	p.pos++

	if p.pendingFunc != "" {
		p.handlePendingFunc(line, trimmed)
		return
	}

	if p.pendingVarName != "" {
		p.handlePendingVar(line, trimmed)
		return
	}

	if p.inFunc {
		p.processFuncLine(line)
		return
	}

	if p.condDepth > 0 {
		p.processCondLine(trimmed)
		return
	}

	if opens := countCondOpens(trimmed); opens > 0 {
		p.condDepth = opens
		closes := countCondCloses(trimmed)
		p.condDepth -= closes
		if p.condDepth < 0 {
			p.condDepth = 0
		}
		return
	}

	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return
	}

	if name, ok := isPhaseFuncHeader(trimmed); ok {
		if strings.Contains(trimmed[strings.Index(trimmed, "()")+2:], "{") {
			p.startFunction(name, line)
		} else {
			p.pendingFunc = name
		}
		return
	}

	if strings.HasPrefix(trimmed, "inherit ") || strings.HasPrefix(trimmed, "inherit\t") {
		parts := strings.Fields(stripShellComment(trimmed[len("inherit "):]))
		p.ebuild.Inherit = append(p.ebuild.Inherit, parts...)
		return
	}

	name, value, more, ok := parseVarAssign(trimmed)
	if !ok {
		return
	}
	if more {
		p.pendingVarName = name
		p.pendingVarBuf = []string{value}
		return
	}
	p.ebuild.Variables[name] = value
}

func (p *parser) handlePendingVar(line, trimmed string) {
	p.pendingVarBuf = append(p.pendingVarBuf, line)
	combined := strings.Join(p.pendingVarBuf, "\n")
	if varComplete(combined) {
		p.ebuild.Variables[p.pendingVarName] = combined
		p.pendingVarName = ""
		p.pendingVarBuf = nil
	}
}

func varComplete(value string) bool {
	dq := 0
	sq := 0
	esc := false

	for i := 0; i < len(value); i++ {
		ch := value[i]
		if esc {
			esc = false
			continue
		}
		if ch == '\\' {
			esc = true
			continue
		}
		switch ch {
		case '"':
			if sq == 0 {
				dq ^= 1
			}
		case '\'':
			if dq == 0 {
				sq ^= 1
			}
		}
	}

	return dq == 0 && sq == 0
}

func (p *parser) handlePendingFunc(line, trimmed string) {
	if strings.HasPrefix(trimmed, "{") {
		p.startFunction(p.pendingFunc, line)
		p.pendingFunc = ""
		return
	}
	p.pendingFunc = ""
	p.pos--
}

func (p *parser) startFunction(name, line string) {
	p.inFunc = true
	p.funcName = name
	p.funcLines = []string{line}
	p.braceDepth = countBracesNoComment(line)
	if p.braceDepth <= 0 {
		p.finishFunction()
	}
}

func (p *parser) processFuncLine(line string) {
	p.funcLines = append(p.funcLines, line)
	if p.heredocEnd != "" {
		if p.heredocTabs {
			line = strings.TrimLeft(line, "\t")
		}
		if line == p.heredocEnd {
			p.heredocEnd = ""
		}
		return
	}
	p.braceDepth += countBracesNoComment(line)
	p.heredocEnd, p.heredocTabs = shellHeredocDelimiter(line)
	if p.braceDepth <= 0 {
		p.finishFunction()
	}
}

func (p *parser) processCondLine(trimmed string) {
	p.condDepth += countCondOpens(trimmed) - countCondCloses(trimmed)
	if p.condDepth < 0 {
		p.condDepth = 0
	}
}

func (p *parser) finishFunction() {
	if p.braceDepth < 0 {
		p.braceDepth = 0
	}
	body := strings.Join(p.funcLines, "\n")
	p.ebuild.RawPhases[p.funcName] = body
	p.inFunc = false
	p.funcName = ""
	p.funcLines = nil
	p.heredocEnd = ""
}

func shellHeredocDelimiter(line string) (string, bool) {
	var quote byte
	escaped := false
	for i := 0; i+1 < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			continue
		}
		if ch == '#' && (i == 0 || isShellCommentBoundary(line[i-1])) {
			return "", false
		}
		if ch != '<' || line[i+1] != '<' || i > 0 && line[i-1] == '<' {
			continue
		}
		cursor := i + 2
		if cursor < len(line) && line[cursor] == '<' {
			continue
		}
		tabs := cursor < len(line) && line[cursor] == '-'
		if tabs {
			cursor++
		}
		return heredocWord(strings.TrimLeft(line[cursor:], " \t")), tabs
	}
	return "", false
}

// A here-document delimiter can include punctuation and quoted spaces.
// Perform quote removal without interpreting or executing the word.
func heredocWord(text string) string {
	var word strings.Builder
	var quote byte
	for i := 0; i < len(text); i++ {
		ch := text[i]
		switch {
		case quote == 0 && strings.IndexByte(" \t;|&()<>", ch) >= 0:
			return word.String()
		case quote == 0 && (ch == '\'' || ch == '"'):
			quote = ch
		case ch == quote:
			quote = 0
		case ch == '\\' && quote != '\'' && i+1 < len(text) && (quote == 0 || strings.IndexByte("\\\"$`", text[i+1]) >= 0):
			i++
			word.WriteByte(text[i])
		default:
			word.WriteByte(ch)
		}
	}
	return word.String()
}

func countBracesNoComment(line string) int {
	line = stripShellComment(line)
	depth := 0
	var quote byte
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			continue
		}
		switch ch {
		case '{':
			// Count shell grouping/function braces, not parameter expansion or
			// brace expansion such as ${value} and file{a,b}. Structural braces
			// are shell tokens and therefore have token boundaries.
			if shellBraceToken(line, i) {
				depth++
			}
		case '}':
			if shellBraceToken(line, i) {
				depth--
			}
		}
	}
	return depth
}

func shellBraceToken(line string, index int) bool {
	before := index == 0 || strings.ContainsRune(" \t\r\n;|&()", rune(line[index-1]))
	after := index+1 == len(line) || strings.ContainsRune(" \t\r\n;|&()", rune(line[index+1]))
	return before && after
}

// stripShellComment does not confuse parameter trimming (${value##pattern})
// or quoted hashes with shell comments.
func stripShellComment(line string) string {
	var quote byte
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			continue
		}
		if ch == '#' && (i == 0 || isShellCommentBoundary(line[i-1])) {
			return strings.TrimSpace(line[:i])
		}
	}
	return line
}

func isShellCommentBoundary(ch byte) bool {
	return ch == ' ' || ch == '\t' || strings.ContainsRune(";&|()<>", rune(ch))
}

func isPhaseFuncHeader(trimmed string) (string, bool) {
	parenIdx := strings.Index(trimmed, "()")
	if parenIdx < 0 {
		return "", false
	}
	name := strings.TrimSpace(trimmed[:parenIdx])
	if !knownPhases[name] {
		return "", false
	}
	return name, true
}

func parseVarAssign(trimmed string) (name, value string, more bool, ok bool) {
	hasExport := false
	hasLocal := false
	if after, found := strings.CutPrefix(trimmed, "export "); found {
		trimmed = strings.TrimSpace(after)
		hasExport = true
	} else if after, found := strings.CutPrefix(trimmed, "local "); found {
		trimmed = strings.TrimSpace(after)
		hasLocal = true
	}

	if idx := strings.IndexByte(trimmed, '='); idx > 0 {
		name = strings.TrimSpace(trimmed[:idx])
		value = strings.TrimSpace(trimmed[idx+1:])
		if name == "" || !isValidVarName(name) {
			return "", "", false, false
		}
		if !varComplete(value) {
			return name, value, true, true
		}
		return name, stripShellComment(value), false, true
	}

	// Handle export VAR / local VAR without assignment
	if (hasExport || hasLocal) && trimmed != "" && isValidVarName(trimmed) {
		return trimmed, "", false, true
	}

	return "", "", false, false
}

func isValidVarName(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i, r := range s {
		if i == 0 && !isAlphaOrUS(r) {
			return false
		}
		if !isAlphaNumOrUS(r) {
			return false
		}
	}
	return true
}

func isAlphaOrUS(r rune) bool {
	return (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_'
}

func isAlphaNumOrUS(r rune) bool {
	return isAlphaOrUS(r) || (r >= '0' && r <= '9')
}

func countChar(s string, ch byte) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ch {
			n++
		}
	}
	return n
}

func countCondOpens(trimmed string) int {
	first := firstWord(trimmed)
	switch first {
	case "if", "for", "while", "until", "case":
		return 1
	}
	return 0
}

func countCondCloses(trimmed string) int {
	first := firstWord(trimmed)
	switch first {
	case "fi", "done", "esac":
		return 1
	}
	return 0
}

func firstWord(s string) string {
	if idx := strings.IndexAny(s, " \t;"); idx >= 0 {
		return s[:idx]
	}
	return s
}

// Match the entire shell identifier so that $P cannot consume the start of
// $PN or an unrelated variable such as $PATCHES. Leave shell expressions
// and unknown variables for the evaluation worker.
var identityReference = regexp.MustCompile(`\$(?:\{P[A-Za-z0-9_]*\}|P[A-Za-z0-9_]*)`)

func (e *Ebuild) Vars() map[string]string {
	pf := strings.TrimSuffix(filepath.Base(e.FilePath), ".ebuild")
	pn, pvr, err := atom.SplitPF(pf)
	if err != nil {
		pn = pf
	}
	pv, pr := atom.SplitRevision(pvr)
	p := pn
	if pv != "" {
		p += "-" + pv
	}
	identity := map[string]string{"P": p, "PN": pn, "PV": pv, "PR": pr, "PVR": pvr, "PF": pf}
	expand := func(raw string) string {
		if val, ok := identity[strings.Trim(raw, "${}")]; ok {
			return val
		}
		return raw
	}
	out := make(map[string]string, len(e.Variables))
	for k, val := range e.Variables {
		if strings.Contains(val, "$") {
			val = identityReference.ReplaceAllStringFunc(val, expand)
		}
		out[k] = val
	}
	return out
}

func (e *Ebuild) SourceURIList() []string {
	vars := e.Vars()
	raw, ok := vars["SRC_URI"]
	if !ok {
		return nil
	}

	raw = stripQuotes(raw)
	fields := strings.Fields(raw)
	var uris []string
	skipNext := false
	for _, f := range fields {
		if f == "(" || f == ")" {
			continue
		}
		if strings.HasSuffix(f, "?") && !strings.Contains(f, ":") {
			continue
		}
		if skipNext {
			skipNext = false
			continue
		}
		if f == "->" {
			skipNext = true
			continue
		}
		if arrowIdx := strings.Index(f, "->"); arrowIdx >= 0 {
			f = strings.TrimSpace(f[:arrowIdx])
		}
		if f == "" {
			continue
		}
		uris = append(uris, f)
	}
	return uris
}

func stripQuotes(s string) string {
	for len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			s = s[1 : len(s)-1]
		} else {
			break
		}
	}
	return s
}
