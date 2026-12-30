package portage

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	eapis "github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/gentooling"
)

// Both inspection and resolution consume the same ordered profile inputs.
// A directory is read once, but its contributions apply at each occurrence.
type profileStack struct {
	ActivePath  string
	Directories []string
	Layers      []*profileLayer
}

type profileLayer struct {
	path        string
	parents     []string
	defaults    []profileAssignment
	files       map[string][]ProfileContribution
	rules       map[string][]PackageUseRule
	removals    bool
	unsupported []string
}

type profileAssignment struct {
	configAssignment
	source ProfileSource
}

var policyNames = []string{
	"packages", "package.provided", "use.force", "use.mask", "use.stable.force", "use.stable.mask",
	"package.mask", "package.unmask", "package.use", "package.use.force", "package.use.mask",
	"package.use.stable.force", "package.use.stable.mask", "use.stable", "package.use.stable",
}

type profileRoots map[string]string

func (roots profileRoots) target(link, selector string) (string, error) {
	if selector == "" || selector == "active" {
		target, err := os.Readlink(link)
		if err != nil {
			return "", fmt.Errorf("read active profile: %w", err)
		}
		if !filepath.IsAbs(target) {
			target = profileRelativePath(filepath.Dir(link), target)
		}
		if len(roots) == 0 {
			for _, repo := range profileRepositories([]string{target}) {
				roots[filepath.Base(repo)] = filepath.Join(repo, "profiles")
			}
		}
		return target, nil
	}
	if filepath.IsAbs(selector) {
		return selector, nil
	}
	repo, name, qualified := strings.Cut(selector, ":")
	if !qualified {
		name = selector
	}
	if !filepath.IsLocal(name) || strings.Contains("/"+name+"/", "/../") {
		return "", fmt.Errorf("invalid profile selector %q", selector)
	}
	match := ""
	for key, root := range roots {
		if qualified && key != repo {
			continue
		}
		path := filepath.Join(root, name)
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return "", err
		}
		if match != "" {
			return "", fmt.Errorf("ambiguous profile %q", selector)
		}
		match = path
	}
	if match == "" {
		return "", fmt.Errorf("unknown profile %q", selector)
	}
	return match, nil
}

// Resolve aliases before looking up relative parents or checking cycles.
// Keep the configured profiles root as the boundary, even when it is a link.
func (roots profileRoots) resolve(path string) (string, string, error) {
	root := ""
	// The active link may be relative to /etc/portage. Use its lexical path
	// only to identify the repository, never to resolve the target.
	clean := filepath.Clean(path)
	for _, dir := range roots {
		prefix := dir + string(filepath.Separator)
		if len(dir) <= len(root) {
			continue
		}
		if path == dir || strings.HasPrefix(path, prefix) || clean == dir || strings.HasPrefix(clean, prefix) {
			root = dir
		}
	}
	if root == "" || !filepath.IsAbs(path) {
		return "", "", fmt.Errorf("profile %q escapes configured repositories", path)
	}
	resolved, err := gentooling.ResolveProfileDirectory(root, path)
	return resolved, root, err
}

// Preserve intermediate components until EvalSymlinks resolves them.
// filepath.Join would collapse link/.. and even missing/.. before lookup.
func profileRelativePath(dir, ref string) string {
	return dir + string(filepath.Separator) + ref
}

func (roots profileRoots) parent(path, ref string) (string, error) {
	if repo, sub, qualified := strings.Cut(ref, ":"); qualified {
		root := roots[repo]
		if root == "" || !filepath.IsLocal(sub) {
			return "", fmt.Errorf("invalid profile parent %q in %s", ref, path)
		}
		return profileRelativePath(root, sub), nil
	}
	if filepath.IsAbs(ref) {
		return "", fmt.Errorf("absolute profile parent %q in %s", ref, path)
	}
	return profileRelativePath(path, ref), nil
}

func readProfileStack(ctx context.Context, paths gentooling.SystemPaths, selector string) (profileStack, error) {
	if err := ctx.Err(); err != nil {
		return profileStack{}, err
	}
	roots := profileRoots{}
	for _, repo := range paths.Repositories {
		if roots[repo.Name] != "" {
			return profileStack{}, fmt.Errorf("duplicate profile repository %q", repo.Name)
		}
		roots[repo.Name] = filepath.Join(repo.Path, "profiles")
	}
	active, err := roots.target(paths.ActiveProfile, selector)
	if err != nil {
		return profileStack{}, err
	}
	var result profileStack
	defaults := map[string]string{}
	profileSets := map[string]bool{}
	layers := map[string]*profileLayer{}
	stack := map[string]bool{}
	remaining := 4096
	var visit func(string) error
	visit = func(path string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		path, root, err := roots.resolve(path)
		if err != nil {
			return err
		}
		if stack[path] {
			return fmt.Errorf("%w: %s", gentooling.ErrProfileCycle, path)
		}
		if remaining == 0 {
			return fmt.Errorf("profile inheritance exceeds 4096 layers at %q", path)
		}
		remaining--
		layer := layers[path]
		if layer == nil {
			// PMS 4.4 and 5.2.2. Always validate the owning repository,
			// even if inferred from make.profile and the child has an eapi.
			// No intermediate directory can supply the default.
			if _, ok := defaults[root]; !ok {
				level, err := repositoryProfileEAPI(root)
				if err != nil {
					return err
				}
				if !eapis.Lookup(level).InheritProfileEAPI {
					level = "0"
				}
				defaults[root] = level
				enabled, err := repositoryProfileSet(root)
				if err != nil {
					return err
				}
				profileSets[root] = enabled
			}
			l, err := readProfileLayer(path, defaults[root])
			if err != nil {
				return err
			}
			if profileSets[root] {
				for _, line := range l.files["packages"] {
					if !strings.HasPrefix(strings.TrimPrefix(line.Value, "-"), "*") {
						l.files["profile-set"] = append(l.files["profile-set"], line)
					}
				}
			}
			layer = l
			layers[path] = l
		}
		stack[path] = true
		for _, ref := range layer.parents {
			parent, err := roots.parent(path, ref)
			if err != nil {
				return err
			}
			if err := visit(parent); err != nil {
				return err
			}
		}
		delete(stack, path)
		result.Layers = append(result.Layers, layer)
		result.Directories = append(result.Directories, path)
		return nil
	}
	if err := visit(active); err != nil {
		return profileStack{}, err
	}
	result.ActivePath = result.Directories[len(result.Directories)-1]
	return result, nil
}

func localProfileDirectory(configRoot string) (string, error) {
	path := filepath.Join(configRoot, "profile")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("invalid local profile directory %q", path)
	}
	return path, nil
}

// Portage adds an administrator layer after the selected profile. It
// contributes policy and defaults without changing profile identity. The
// profile-only inspection and comparison commands intentionally omit it.
func (stack *profileStack) addLocalPolicy(configRoot string) error {
	path, err := localProfileDirectory(configRoot)
	if err != nil || path == "" {
		return err
	}
	layer, err := readPolicyLayer(path, "9", true)
	if err != nil {
		return err
	}
	stack.Layers = append(stack.Layers, layer)
	stack.Directories = append(stack.Directories, path)
	return nil
}

func readProfileLayer(path, fallback string) (*profileLayer, error) {
	return readPolicyLayer(path, fallback, false)
}

func readPolicyLayer(path, fallback string, local bool) (*profileLayer, error) {
	eapi, err := profileEAPI(path, fallback)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	l := &profileLayer{path: path, files: make(map[string][]ProfileContribution), rules: make(map[string][]PackageUseRule)}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		// The local layer has no parents. LoadConfig already reads the
		// administrator's package.provided, including its directory form.
		if local && (name == "parent" || name == "package.provided") {
			continue
		}
		file := filepath.Join(path, name)
		switch name {
		case "eapi", "deprecated":
			continue
		case "parent", "make.defaults":
			info, err := os.Stat(file)
			if err != nil {
				return nil, err
			}
			if !info.Mode().IsRegular() {
				return nil, fmt.Errorf("invalid profile file %q", file)
			}
			if name == "parent" {
				lines, err := profileLines(file)
				if err != nil {
					return nil, err
				}
				for _, line := range lines {
					l.parents = append(l.parents, line.Value)
				}
			} else {
				l.defaults, err = readProfileDefaults(file)
				if err != nil {
					return nil, err
				}
			}
		default:
			if !slices.Contains(policyNames, name) {
				if !entry.IsDir() {
					l.unsupported = append(l.unsupported, file)
				}
				continue
			}
			if err := l.readPolicy(file, name, eapi); err != nil {
				return nil, err
			}
		}
	}
	return l, nil
}

func (l *profileLayer) readPolicy(file, name string, eapi string) error {
	features := eapis.Lookup(eapi)
	switch name {
	case "package.provided":
		if !features.PackageProvided {
			return nil
		}
	case "use.stable", "package.use.stable":
		if !features.StableDefaults {
			return nil
		}
	case "use.stable.force", "use.stable.mask", "package.use.stable.force", "package.use.stable.mask":
		if !features.StableMasks {
			return nil
		}
	}
	files, dir, err := configInputFiles(file)
	if err != nil {
		return err
	}
	if dir && (!features.ProfileDirectories || name == "packages" || name == "package.provided") {
		return fmt.Errorf("profile EAPI %s does not support a directory at %q", eapi, file)
	}
	lines, err := profileContributions(files)
	if err != nil {
		return err
	}
	l.files[name] = lines
	for _, line := range lines {
		if name == "packages" {
			if raw, ok := strings.CutPrefix(strings.TrimPrefix(line.Value, "-"), "*"); ok {
				if _, err := atom.ParsePackageAtom(raw); err != nil {
					return fmt.Errorf("invalid system entry at %s:%d: %q: %w", line.Source.Path, line.Source.Line, line.Value, err)
				}
			}
		}
		if name == "use.stable" || name == "package.use.stable" {
			value := line.Value
			if name == "package.use.stable" {
				value = strings.TrimPrefix(value, "-")
			}
			if !validStableRule(value, name == "package.use.stable") {
				return fmt.Errorf("invalid stable USE rule at %s:%d: %q", line.Source.Path, line.Source.Line, line.Value)
			}
		}
		if strings.HasPrefix(name, "package.use") {
			fields := strings.Fields(line.Value)
			if len(fields) < 2 {
				return fmt.Errorf("malformed package flag rule at %s:%d", line.Source.Path, line.Source.Line)
			}
			l.removals = l.removals || strings.HasPrefix(line.Value, "-")
			l.rules[name] = append(l.rules[name], packageProfileRule(name, fields))
		}
	}
	return nil
}

func packageProfileRule(name string, fields []string) PackageUseRule {
	flags := fields[1:]
	if isRestriction(name) {
		flags = restrictionFlags(flags)
	}
	return PackageUseRule{Atom: fields[0], Flags: flags}
}

// Subtract exact lines before applying algorithm 5.1. The same parent can
// appear on both sides of a removal. Never edit a cached parent in place.
func stackPackageRules(layers []*profileLayer) []*profileLayer {
	if !slices.ContainsFunc(layers, func(l *profileLayer) bool { return l.removals }) {
		return layers
	}
	out := slices.Clone(layers)
	for _, name := range policyNames {
		if !strings.HasPrefix(name, "package.use") {
			continue
		}
		lines := make([][]ProfileContribution, len(layers))
		for i, l := range layers {
			lines[i] = l.files[name]
		}
		for i, kept := range gentooling.StackProfileLines(lines, func(c ProfileContribution) string { return c.Value }) {
			if len(kept) == len(lines[i]) {
				continue
			}
			if out[i] == layers[i] {
				layer := *layers[i]
				layer.rules = maps.Clone(layer.rules)
				out[i] = &layer
			}
			var rules []PackageUseRule
			for _, line := range kept {
				rules = append(rules, packageProfileRule(name, strings.Fields(line.Value)))
			}
			out[i].rules[name] = rules
		}
	}
	return out
}

func (l *profileLayer) values(name string) []string {
	var result []string
	for _, c := range l.files[name] {
		value := c.Value
		if name == "packages" {
			if !strings.HasPrefix(strings.TrimPrefix(value, "-"), "*") {
				continue
			}
			value = strings.Replace(value, "*", "", 1)
		}
		result = append(result, value)
	}
	if isRestriction(name) && !strings.HasPrefix(name, "package.") {
		return restrictionFlags(result)
	}
	return result
}

func isRestriction(name string) bool {
	return strings.Contains(name, "use.") && (strings.HasSuffix(name, ".mask") || strings.HasSuffix(name, ".force"))
}

// Algorithm 5.1 checks for flag before checking for -flag in one global
// file or one package rule. Preserve order between rules and profiles.
func restrictionFlags(flags []string) []string {
	if len(flags) < 2 {
		return flags
	}
	positive := make(map[string]bool, len(flags))
	for _, f := range flags {
		if !strings.HasPrefix(f, "-") {
			positive[f] = true
		}
	}
	out := flags[:0]
	for _, f := range flags {
		if name, negative := strings.CutPrefix(f, "-"); negative && positive[name] {
			continue
		}
		out = append(out, f)
	}
	return out
}

func readProfileDefaults(path string) ([]profileAssignment, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(data), "\n")
	var result []profileAssignment
	for i := 0; i < len(lines); i++ {
		// Spaces before an unescaped newline are data inside an open quote.
		line := strings.TrimLeft(lines[i], " \t")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		start := i + 1
		for strings.HasSuffix(line, "\\") || hasUnclosedShellQuote(line) {
			i++
			if i >= len(lines) {
				return nil, fmt.Errorf("unterminated assignment at %s:%d", path, start)
			}
			if strings.HasSuffix(line, "\\") {
				line = strings.TrimSuffix(line, "\\")
			} else {
				line += "\n"
			}
			line += lines[i]
		}
		key, raw, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("invalid profile assignment at %s:%d", path, start)
		}
		result = append(result, profileAssignment{configAssignment{strings.TrimSpace(key), unquote(strings.TrimSpace(raw))}, ProfileSource{path, start}})
	}
	return result, nil
}

// Unstarred packages are only selections in repositories that opt in.
func repositoryProfileSet(root string) (bool, error) {
	data, err := os.ReadFile(filepath.Join(filepath.Dir(root), "metadata", "layout.conf"))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	enabled := false
	for _, line := range strings.Split(string(data), "\n") {
		line, _, _ = strings.Cut(line, "#")
		key, values, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(key) == "profile-formats" {
			enabled = slices.Contains(strings.Fields(values), "profile-set")
		}
	}
	return enabled, nil
}
