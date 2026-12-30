package portage

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	eapis "github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/gentooling"
)

// ValidateRepositoryProfiles enforces PMS 4.4 even when the selected
// profile has its own EAPI or metadata comes entirely from a cache.
func ValidateRepositoryProfiles(root string) error {
	_, err := repositoryProfileEAPI(filepath.Join(root, "profiles"))
	return err
}

func repositoryProfileEAPI(profiles string) (string, error) {
	level, err := profileEAPI(profiles, "0")
	if err != nil {
		return "", err
	}
	return level, validateRepositoryName(profiles)
}

func validateRepositoryName(profiles string) error {
	return validateRepositoryNameIn(gentooling.RepositoryFiles{}, profiles)
}

func validateRepositoryNameIn(files gentooling.RepositoryFiles, profiles string) error {
	path := filepath.Join(profiles, "repo_name")
	fi, err := configInputStatIn(files, path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("invalid repository name file %q", path)
	}
	data, err := files.ReadFile(path)
	if err != nil {
		return err
	}
	if !atom.ValidRepositoryName(strings.TrimSuffix(string(data), "\n")) {
		return fmt.Errorf("invalid repository name in %s", path)
	}
	return nil
}

func profileEAPI(dir, fallback string) (string, error) {
	path := filepath.Join(dir, "eapi")
	fi, err := configInputStat(path)
	if os.IsNotExist(err) {
		return fallback, nil
	}
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("invalid profile EAPI file %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	value := strings.TrimSuffix(string(data), "\n")
	if !eapis.Lookup(value).Known {
		return "", fmt.Errorf("unsupported profile EAPI %q in %s", value, path)
	}
	return value, nil
}

// A policy is a sequence of global and package changes. Keep only the last
// global assignment to each flag and any package changes that follow it.
// This preserves layer order without rescanning the tree for each candidate.
type profileRules struct {
	global   []string
	packages []PackageUseRule
	index    map[string][]PackageUseRule
}

func (r *profileRules) add(flags []string, rules []PackageUseRule) {
	if len(flags) > 0 {
		r.packages = append(r.packages, PackageUseRule{Atom: "*/*", Flags: flags})
	}
	r.packages = append(r.packages, rules...)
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
		if candidate, ok := cachedPolicyAtom(cpv); ok {
			cp = candidate.CP()
		}
	}
	rules := r.packages
	if cp != "" && r.index != nil {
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

func (cfg *Config) applyProfilePolicy(layers []*profileLayer) {
	p := new(profilePolicy)
	var provided []string
	for _, l := range stackPackageRules(layers) {
		cfg.SystemSet = applyOrderedChanges(cfg.SystemSet, l.values("packages"))
		cfg.ProfileSet = applyOrderedChanges(cfg.ProfileSet, l.values("profile-set"))
		provided = applyOrderedChanges(provided, l.values("package.provided"))
		cfg.UseStableMask = applyOrderedChanges(cfg.UseStableMask, l.values("use.stable.mask"))
		cfg.UseStableForce = applyOrderedChanges(cfg.UseStableForce, l.values("use.stable.force"))
		cfg.PackageUseForceRules = append(cfg.PackageUseForceRules, l.rules["package.use.force"]...)
		cfg.PackageUseMaskRules = append(cfg.PackageUseMaskRules, l.rules["package.use.mask"]...)
		cfg.PackageUseStableForceRules = append(cfg.PackageUseStableForceRules, l.rules["package.use.stable.force"]...)
		cfg.PackageUseStableMaskRules = append(cfg.PackageUseStableMaskRules, l.rules["package.use.stable.mask"]...)
		// PMS 5.2.10–12. Apply global then package restrictions within
		// each layer, including stable variants only when applicable.
		p.stable.defaults.add(l.values("use.stable"), nil)
		for _, v := range []*profileVariant{&p.normal, &p.stable} {
			v.defaults.add(nil, l.rules["package.use"])
			v.mask.add(l.values("use.mask"), nil)
			v.force.add(l.values("use.force"), nil)
			if v == &p.stable {
				v.mask.add(l.values("use.stable.mask"), nil)
				v.force.add(l.values("use.stable.force"), nil)
			}
			v.mask.add(nil, l.rules["package.use.mask"])
			v.force.add(nil, l.rules["package.use.force"])
		}
		p.stable.defaults.add(nil, l.rules["package.use.stable"])
		p.stable.mask.add(nil, l.rules["package.use.stable.mask"])
		p.stable.force.add(nil, l.rules["package.use.stable.force"])
	}
	for _, v := range []*profileVariant{&p.normal, &p.stable} {
		v.defaults.compile(false)
		v.force.compile(true)
		v.mask.compile(true)
	}
	cfg.profile = p
	cfg.UseForce = p.normal.force.global
	cfg.UseMask = p.normal.mask.global
	cfg.PackageProvided = applyAtomChanges(provided, cfg.PackageProvided)
	cfg.PackageUseForce = profileRuleMap(cfg.PackageUseForceRules)
	cfg.PackageUseMask = profileRuleMap(cfg.PackageUseMaskRules)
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
	if _, err := atom.ParsePackageAtom(fields[0]); err != nil {
		return false
	}
	for _, flag := range fields[1:] {
		if !stableFlag.MatchString(flag) {
			return false
		}
	}
	return true
}

func profileContributions(files []string) ([]ProfileContribution, error) {
	var lines []ProfileContribution
	for _, name := range files {
		part, err := profileLines(name)
		if err != nil {
			return nil, err
		}
		lines = append(lines, part...)
	}
	return lines, nil
}
