package portage

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/airencracken/gentooling"
)

// gentooling validates and reads each directory once. PMS 5.2.1 requires
// replaying its contributions at every occurrence in the parent tree.
func expandedProfileOrder(active string, parents map[string][]string, repos []gentooling.RepositoryPath) ([]string, error) {
	roots := map[string]string{}
	for _, repo := range repos {
		roots[repo.Name] = filepath.Join(repo.Path, "profiles")
	}
	if len(roots) == 0 {
		for _, root := range profileRepositories([]string{active}) {
			roots[filepath.Base(root)] = filepath.Join(root, "profiles")
		}
	}
	var order []string
	remaining := 4096
	var visit func(string) error
	visit = func(path string) error {
		// Bound the expanded tree, including deep chains of single parents.
		if remaining == 0 {
			return fmt.Errorf("profile inheritance exceeds 4096 layers at %q", path)
		}
		remaining--
		refs, ok := parents[path]
		if !ok {
			return fmt.Errorf("unresolved profile parent %q", path)
		}
		for _, parent := range refs {
			target := filepath.Join(path, parent)
			if repo, sub, ok := strings.Cut(parent, ":"); ok {
				target = filepath.Join(roots[repo], sub)
			}
			if err := visit(target); err != nil {
				return err
			}
		}
		order = append(order, path)
		return nil
	}
	err := visit(active)
	return order, err
}

func replayProfile(info *gentooling.Profile, repos []gentooling.RepositoryPath) error {
	parents := make(map[string][]string, len(info.Layers))
	layers := make(map[string]gentooling.ProfileLayer, len(info.Layers))
	for _, l := range info.Layers {
		parents[l.Path] = l.Parents
		layers[l.Path] = l
	}
	order, err := expandedProfileOrder(info.ActivePath, parents, repos)
	if err != nil {
		return err
	}
	if len(order) == len(info.Layers) {
		return nil
	}
	*info = gentooling.Profile{ActivePath: info.ActivePath, Directories: order, MakeDefaults: make(map[string]string)}
	for _, path := range order {
		l := layers[path]
		info.Layers = append(info.Layers, l)
		for k, v := range l.MakeDefaults {
			info.MakeDefaults[k] = v
		}
		info.System = applyOrderedChanges(info.System, l.System)
		info.PackageProvided = applyOrderedChanges(info.PackageProvided, l.PackageProvided)
		info.UseMask = applyOrderedChanges(info.UseMask, l.UseMask)
		info.UseForce = applyOrderedChanges(info.UseForce, l.UseForce)
		info.UseStableMask = applyOrderedChanges(info.UseStableMask, l.UseStableMask)
		info.UseStableForce = applyOrderedChanges(info.UseStableForce, l.UseStableForce)
		info.PackageUse = append(info.PackageUse, l.PackageUse...)
		info.PackageUseForce = append(info.PackageUseForce, l.PackageUseForce...)
		info.PackageUseMask = append(info.PackageUseMask, l.PackageUseMask...)
		info.PackageUseStableForce = append(info.PackageUseStableForce, l.PackageUseStableForce...)
		info.PackageUseStableMask = append(info.PackageUseStableMask, l.PackageUseStableMask...)
	}
	return nil
}

func profileEAPI(dir string) (int, error) {
	read := func(path string) (int, error) {
		fi, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return -1, nil
		}
		if err != nil {
			return 0, err
		}
		if !fi.Mode().IsRegular() {
			return 0, fmt.Errorf("invalid profile EAPI file %q", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return 0, err
		}
		value := strings.TrimSuffix(string(data), "\n")
		if len(value) != 1 || value[0] < '0' || value[0] > '9' {
			return 0, fmt.Errorf("unsupported profile EAPI %q in %s", value, path)
		}
		return int(value[0] - '0'), nil
	}
	value, err := read(filepath.Join(dir, "eapi"))
	if err != nil || value >= 0 {
		return value, err
	}
	for dir != filepath.Dir(dir) {
		if filepath.Base(dir) == "profiles" {
			top, err := read(filepath.Join(dir, "eapi"))
			if err != nil || top == 9 {
				return top, err
			}
			break
		}
		dir = filepath.Dir(dir)
	}
	return 0, nil
}

// A policy is a sequence of global and package changes. Keep only the last
// global assignment to each flag and any package changes that follow it.
// This preserves layer order without rescanning the tree for each candidate.
type profileRules struct {
	global   []string
	packages []PackageUseRule
	index    map[string][]PackageUseRule
}

func (r *profileRules) add(flags []string, rules []gentooling.PackageFlagRule) {
	if len(flags) > 0 {
		r.packages = append(r.packages, PackageUseRule{Atom: "*/*", Flags: flags})
	}
	r.packages = append(r.packages, profilePackageRules(rules)...)
}

func (r *profileRules) compile(restriction bool) {
	last := map[string]int{}
	reset := -1
	for i, rule := range r.packages {
		if rule.Atom != "*/*" {
			continue
		}
		for _, f := range rule.Flags {
			last[strings.TrimPrefix(f, "-")] = i
			if f == "-*" {
				reset = i
			}
		}
		r.global = append(r.global, rule.Flags...)
	}
	if restriction {
		r.global = applyOrderedChanges(nil, r.global)
	}
	filtered := r.packages[:0]
	for i, rule := range r.packages {
		if rule.Atom == "*/*" || i < reset {
			continue
		}
		var flags []string
		for _, f := range rule.Flags {
			if last[strings.TrimPrefix(f, "-")] <= i {
				flags = append(flags, f)
			}
		}
		if len(flags) > 0 {
			filtered = append(filtered, PackageUseRule{Atom: rule.Atom, Flags: flags})
		}
	}
	clear(r.packages[len(filtered):])
	r.packages = filtered
	r.index = indexUseRules(filtered)
}

func (r *profileRules) changes(cp, cpv, slot, repo string) []string {
	if len(r.packages) == 0 {
		return nil
	}
	if cp == "" {
		if candidate, ok := cachedGentoolingCPV(cpv); ok {
			cp = candidate.Category + "/" + candidate.Package
		}
	}
	rules := r.packages
	if cp != "" {
		rules = r.index[cp]
	}
	return packagePolicyChangesFor(rules, cpv, slot, repo)
}

func (r *profileRules) restrictions(cp, cpv, slot, repo string) []string {
	return applyOrderedChanges(r.global, r.changes(cp, cpv, slot, repo))
}

type profileVariant struct{ defaults, force, mask profileRules }
type profilePolicy struct {
	normal, stable profileVariant
}

func (p *profilePolicy) variant(stable bool) *profileVariant {
	if stable {
		return &p.stable
	}
	return &p.normal
}

func compileProfilePolicy(layers []gentooling.ProfileLayer) (*profilePolicy, error) {
	p := new(profilePolicy)
	for _, l := range layers {
		eapi, err := profileEAPI(l.Path)
		if err != nil {
			return nil, err
		}
		if eapi == 9 {
			flags, err := readStableDefaults(filepath.Join(l.Path, "use.stable"))
			if err != nil {
				return nil, err
			}
			var values []string
			for _, flag := range flags {
				values = append(values, flag.Value)
			}
			p.stable.defaults.add(values, nil)
		}
		for _, v := range []*profileVariant{&p.normal, &p.stable} {
			v.defaults.add(nil, l.PackageUse)
			v.mask.add(l.UseMask, nil)
			v.force.add(l.UseForce, nil)
			if v == &p.stable && eapi >= 5 {
				v.mask.add(l.UseStableMask, nil)
				v.force.add(l.UseStableForce, nil)
			}
			v.mask.add(nil, l.PackageUseMask)
			v.force.add(nil, l.PackageUseForce)
		}
		if eapi >= 5 {
			p.stable.mask.add(nil, l.PackageUseStableMask)
			p.stable.force.add(nil, l.PackageUseStableForce)
		}
		if eapi == 9 {
			lines, err := readStableDefaults(filepath.Join(l.Path, "package.use.stable"))
			if err != nil {
				return nil, err
			}
			for _, line := range lines {
				fields := strings.Fields(line.Value)
				p.stable.defaults.packages = append(p.stable.defaults.packages, PackageUseRule{Atom: fields[0], Flags: fields[1:]})
			}
		}
	}
	for _, v := range []*profileVariant{&p.normal, &p.stable} {
		v.defaults.compile(false)
		v.force.compile(true)
		v.mask.compile(true)
	}
	return p, nil
}

func readStableDefaults(path string) ([]ProfileContribution, error) {
	lines, err := stableContributions(path)
	if err != nil {
		return nil, err
	}
	for _, line := range lines {
		if !validStableRule(line.Value, filepath.Base(path) == "package.use.stable") {
			return nil, fmt.Errorf("invalid stable USE rule at %s:%d: %q", line.Source.Path, line.Source.Line, line.Value)
		}
	}
	return lines, nil
}

// PMS 3.1.4 allows a leading minus here only as an instruction to disable.
var stableFlag = regexp.MustCompile("^-?[A-Za-z0-9][A-Za-z0-9+_@-]*$")

func validStableRule(line string, perPackage bool) bool {
	if !perPackage {
		return stableFlag.MatchString(line)
	}
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return false
	}
	if _, ok := cachedGentoolingPolicyAtom(fields[0]); !ok {
		return false
	}
	for _, flag := range fields[1:] {
		if !stableFlag.MatchString(flag) {
			return false
		}
	}
	return true
}

func stableContributions(path string) ([]ProfileContribution, error) {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if fi.Mode().IsRegular() {
		return profileLines(path)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("invalid profile file %q", path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	var lines []ProfileContribution
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || e.IsDir() {
			continue
		}
		name := filepath.Join(path, e.Name())
		if !e.Type().IsRegular() {
			return nil, fmt.Errorf("invalid profile file %q", name)
		}
		part, err := profileLines(name)
		if err != nil {
			return nil, err
		}
		lines = append(lines, part...)
	}
	return lines, nil
}
