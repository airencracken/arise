// Package pythoncleaner inventories Gentoo Python interpreter transitions and
// builds typed repair evidence without executing Python or Portage.
package pythoncleaner

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/vdb"
)

type Policy struct {
	Targets      []string `json:"targets"`
	SingleTarget string   `json:"single_target,omitempty"`
	Preference   []string `json:"preference"`
}

type Interpreter struct {
	Target  string `json:"target"`
	Version string `json:"version"`
	CPV     string `json:"cpv"`
	Slot    string `json:"slot"`
}

type Reason struct {
	Kind     string `json:"kind"`
	Evidence string `json:"evidence"`
	Target   string `json:"target,omitempty"`
}

type Consumer struct {
	CPV              string   `json:"cpv"`
	Atom             string   `json:"atom"`
	EnabledTargets   []string `json:"enabled_targets"`
	SupportedTargets []string `json:"supported_targets"`
	Dependencies     []string `json:"dependencies"`
	Reasons          []Reason `json:"reasons"`
}

type Removal struct {
	Interpreter Interpreter `json:"interpreter"`
	Blockers    []string    `json:"blockers"`
	Safe        bool        `json:"safe"`
}

type Orphan struct {
	Path   string `json:"path"`
	Target string `json:"target"`
}

type InterpreterProblem struct {
	Target string `json:"target"`
	Path   string `json:"path"`
	Detail string `json:"detail"`
}

type Report struct {
	Broken          []InterpreterProblem `json:"broken_interpreters,omitempty"`
	InventoryIssues []string             `json:"inventory_issues,omitempty"`
	Policy          Policy               `json:"policy"`
	Interpreters    []Interpreter        `json:"interpreters"`
	Missing         []string             `json:"missing_targets"`
	Consumers       []Consumer           `json:"consumers"`
	Removals        []Removal            `json:"removals"`
	Orphans         []Orphan             `json:"orphans"`
	OmittedOrphans  int                  `json:"omitted_orphans"`
}

var (
	pythonPathRE    = regexp.MustCompile(`/usr/lib(?:32|64|x32)?/python([0-9]+\.[0-9]+t?)(?:/|$)`)
	libPythonRE     = regexp.MustCompile(`^libpython([0-9]+\.[0-9]+t?)[^,]*`)
	shebangRE       = regexp.MustCompile(`^#![ \t]*(?:/usr/bin/env(?:[ \t]+-S)?[ \t]+|/usr/bin/)(python[0-9]+\.[0-9]+t?)(?:[ \t]|$)`)
	targetVersionRE = regexp.MustCompile(`^[0-9]+\.[0-9]+t?$`)
)

func Check(vdbRoot, root string, policy Policy) (Report, error) {
	return CheckContext(context.Background(), vdbRoot, root, policy)
}

func CheckContext(ctx context.Context, vdbRoot, root string, policy Policy) (Report, error) {
	policy.Targets = orderedTargets(policy.Targets)
	policy.Preference = orderedTargets(policy.Preference)
	if policy.SingleTarget != "" {
		normalized := normalizeTarget(policy.SingleTarget)
		if normalized == "" {
			return Report{}, fmt.Errorf("python-cleaner: invalid PYTHON_SINGLE_TARGET %q", policy.SingleTarget)
		}
		policy.SingleTarget = normalized
	}
	if len(policy.Targets) == 0 {
		return Report{}, fmt.Errorf("python-cleaner: effective PYTHON_TARGETS is empty")
	}
	packages, issues, err := vdb.ScanWithIssues(ctx, vdbRoot, true)
	if err != nil {
		return Report{}, err
	}
	report := Report{
		Policy: policy, Interpreters: []Interpreter{}, Missing: []string{},
		Consumers: []Consumer{}, Removals: []Removal{}, Orphans: []Orphan{},
	}
	for _, issue := range issues {
		report.InventoryIssues = append(report.InventoryIssues, issue.Error())
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return Report{}, err
	}
	defer tree.Close()
	installedTargets := map[string]Interpreter{}
	stdlib := map[string]string{}
	for _, pkg := range packages {
		if pkg.CP() != "dev-lang/python" {
			continue
		}
		target := versionTarget(pkg.Slot)
		if target == "" {
			continue
		}
		interpreter := Interpreter{Target: target, Version: pkg.Version, CPV: pkg.CPV(), Slot: pkg.Slot}
		report.Interpreters = append(report.Interpreters, interpreter)
		installedTargets[target] = interpreter
		for _, reason := range InspectPayload(tree, pkg, policy.Targets) {
			if stdlib[reason.Target] == "" {
				stdlib[reason.Target] = reason.Evidence
			}
		}
	}
	sort.Slice(report.Interpreters, func(i, j int) bool { return report.Interpreters[i].Target < report.Interpreters[j].Target })
	for _, target := range policy.Targets {
		if _, exists := installedTargets[target]; !exists {
			report.Missing = append(report.Missing, target)
			continue
		}
		name := strings.TrimPrefix(confinedInterpreter("/", target), "/")
		info, err := tree.Stat(name)
		if err == nil && stdlib[target] != "" {
			err = fmt.Errorf("damaged standard library: %s", stdlib[target])
		}
		if err == nil && (!info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0) {
			err = fmt.Errorf("expected an executable regular file")
		}
		if err != nil {
			report.Broken = append(report.Broken, InterpreterProblem{target, confinedInterpreter(root, target), err.Error()})
		}
	}

	blockers := make(map[string]map[string]bool)
	unknownBlockers := map[string]bool{}
	consumers, err := inspectConsumers(ctx, tree, packages, vdbRoot, root, policy)
	if err != nil {
		return Report{}, err
	}
	for i, consumer := range consumers {
		if len(consumer.Reasons) == 0 {
			continue
		}
		pkg := packages[i]
		for _, reason := range consumer.Reasons {
			if reason.Kind == "shebang-probe-unavailable" {
				unknownBlockers[pkg.CP()] = true
			}
			if reason.Target != "" && !contains(policy.Targets, reason.Target) {
				if blockers[reason.Target] == nil {
					blockers[reason.Target] = map[string]bool{}
				}
				blockers[reason.Target][pkg.CP()] = true
			}
		}
		report.Consumers = append(report.Consumers, consumer)
	}
	sort.Slice(report.Consumers, func(i, j int) bool { return report.Consumers[i].CPV < report.Consumers[j].CPV })
	for _, interpreter := range report.Interpreters {
		if contains(policy.Targets, interpreter.Target) {
			continue
		}
		var blocked []string
		if len(report.InventoryIssues) != 0 {
			blocked = append(blocked, "incomplete installed package inventory")
		}
		for cp := range blockers[interpreter.Target] {
			blocked = append(blocked, cp)
		}
		for cp := range unknownBlockers {
			blocked = append(blocked, cp+" (probe unavailable)")
		}
		if contains(policy.Preference, interpreter.Target) {
			blocked = append(blocked, "python-exec preference")
		}
		sort.Strings(blocked)
		report.Removals = append(report.Removals, Removal{
			Interpreter: interpreter, Blockers: blocked, Safe: len(blocked) == 0,
		})
	}
	if len(report.InventoryIssues) != 0 {
		return report, nil
	}
	report.Orphans, report.OmittedOrphans, err = findOrphans(root, packages, policy.Targets, 1000)
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

func packageDependencyCPs(pkg vdb.Package) ([]string, error) {
	seen := map[string]bool{}
	for name, value := range map[string]string{
		"DEPEND": pkg.Depend, "RDEPEND": pkg.RDepend, "BDEPEND": pkg.BDepend,
		"IDEPEND": pkg.IDepend, "PDEPEND": pkg.PDepend,
	} {
		if strings.TrimSpace(value) == "" {
			continue
		}
		tree, err := depstring.Parse(value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		for _, raw := range tree.Atoms() {
			parsed, err := atom.Parse(raw)
			if err != nil || parsed.Category == "" || parsed.Package == "" {
				return nil, fmt.Errorf("%s: invalid atom %q", name, raw)
			}
			seen[parsed.CP()] = true
		}
	}
	result := make([]string, 0, len(seen))
	for cp := range seen {
		result = append(result, cp)
	}
	sort.Strings(result)
	return result, nil
}

func findOrphans(root string, packages []vdb.Package, desired []string, limit int) ([]Orphan, int, error) {
	treeRoot, err := os.OpenRoot(root)
	if err != nil {
		return nil, 0, err
	}
	defer treeRoot.Close()
	files := treeRoot.FS()
	// Only site-packages ownership can affect this walk. Avoid retaining
	// a second index of every installed file on the system.
	owned := map[string]bool{}
	for _, pkg := range packages {
		if !strings.Contains(pkg.Contents, "site-packages/") {
			continue
		}
		for line := range matchingLines(pkg.Contents, "/site-packages/") {
			entry, ok := contents.ParseLine(line)
			if !ok {
				return nil, 0, fmt.Errorf("python-cleaner: malformed site-packages ownership in %s", pkg.CPV())
			}
			if entry.Type == "obj" || entry.Type == "sym" {
				owned[filepath.Clean(entry.Path)] = true
			}
		}
	}
	result := []Orphan{}
	omitted := 0
	for _, relative := range []string{"usr/lib", "usr/lib32", "usr/lib64", "usr/libx32"} {
		entries, err := fs.ReadDir(files, relative)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "python") {
				continue
			}
			target := normalizeTarget(entry.Name())
			if target == "" || contains(desired, target) {
				continue
			}
			tree := filepath.Join(relative, entry.Name(), "site-packages")
			err := fs.WalkDir(files, tree, func(path string, item os.DirEntry, walkErr error) error {
				if os.IsNotExist(walkErr) {
					return filepath.SkipDir
				}
				if walkErr != nil {
					return walkErr
				}
				if item.IsDir() {
					return nil
				}
				if item.Type()&os.ModeSymlink != 0 {
					return nil
				}
				info, err := item.Info()
				if err != nil {
					return err
				}
				if !info.Mode().IsRegular() {
					return nil
				}
				if strings.HasSuffix(item.Name(), ".pyc") || strings.HasSuffix(item.Name(), ".pyo") ||
					strings.Contains(filepath.ToSlash(path), "/__pycache__/") {
					return nil
				}
				if owned["/"+path] {
					return nil
				}
				if limit <= 0 || len(result) < limit {
					result = append(result, Orphan{Path: filepath.Join(root, path), Target: target})
				} else {
					omitted++
				}
				return nil
			})
			if err != nil && !os.IsNotExist(err) {
				return nil, 0, err
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result, omitted, nil
}

func packageReasons(vdbRoot, root string, pkg vdb.Package, policy Policy, enabled, supported []string) ([]Reason, error) {
	var reasons []Reason
	if len(enabled) != 0 && intersects(supported, policy.Targets) {
		for _, target := range enabled {
			if !contains(policy.Targets, target) {
				reasons = append(reasons, Reason{
					Kind: "targets-outside-policy", Evidence: strings.Join(enabled, ","), Target: target,
				})
			}
		}
	}
	for _, version := range pythonVersionsInContents(pkg.Contents) {
		target := versionTarget(version)
		if !contains(policy.Targets, target) {
			reasons = append(reasons, Reason{
				Kind: "stale-python-path", Evidence: "python" + version, Target: target,
			})
		}
	}
	neededPath := filepath.Join(vdbRoot, pkg.Category, pkg.Package+"-"+pkg.Version, "NEEDED.ELF.2")
	linked, elfPaths, err := neededPythonEvidence(neededPath)
	if err != nil {
		return nil, fmt.Errorf("python-cleaner: inspect %s linkage: %w", pkg.CPV(), err)
	}
	for _, version := range linked {
		target := versionTarget(version)
		if !contains(policy.Targets, target) {
			reasons = append(reasons, Reason{
				Kind: "stale-libpython", Evidence: "libpython" + version, Target: target,
			})
		}
	}
	shebangs, err := staleShebangs(root, pkg.Contents, policy.Targets, elfPaths)
	if err != nil {
		return nil, fmt.Errorf("python-cleaner: inspect %s shebangs: %w", pkg.CPV(), err)
	}
	reasons = append(reasons, shebangs...)
	return uniqueReasons(reasons), nil
}

// matchingLines visits each matching row once. Skip unrelated portions
// of large manifests without allocating a slice for every installed file.
func matchingLines(data, needle string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for len(data) > 0 {
			i := strings.Index(data, needle)
			if i < 0 {
				return
			}
			start := strings.LastIndexByte(data[:i], '\n') + 1
			line, rest, _ := strings.Cut(data[start:], "\n")
			if !yield(line) {
				return
			}
			data = rest
		}
	}
}

func staleShebangs(root, records string, desired []string, elfPaths map[string]bool) ([]Reason, error) {
	if !strings.Contains(records, "bin/") {
		return nil, nil
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	var reasons []Reason
	for row := range matchingLines(records, "bin/") {
		if !strings.Contains(row, "/usr/bin/") && !strings.Contains(row, "/usr/sbin/") {
			continue
		}
		entry, ok := contents.ParseLine(row)
		if !ok {
			return nil, fmt.Errorf("malformed executable ownership: %q", row)
		}
		path := entry.Path
		if entry.Type != "obj" || elfPaths[path] || (!strings.HasPrefix(path, "/usr/bin/") && !strings.HasPrefix(path, "/usr/sbin/")) {
			continue
		}
		if filepath.Clean(path) != path {
			return nil, fmt.Errorf("unclean executable path: %q", path)
		}
		target, err := scriptTarget(tree, strings.TrimPrefix(path, "/"))
		if err != nil {
			reasons = append(reasons, Reason{Kind: "shebang-probe-unavailable", Evidence: path + ": " + err.Error()})
		} else if target != "" && !contains(desired, target) {
			reasons = append(reasons, Reason{Kind: "stale-shebang", Evidence: path, Target: target})
		}
	}
	return reasons, nil
}

func scriptTarget(tree *os.Root, path string) (string, error) {
	info, err := tree.Lstat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return "", err
	}
	file, err := tree.Open(path)
	if err != nil {
		return "", err
	}
	line, readErr := bufio.NewReaderSize(file, 4096).ReadSlice('\n')
	if err := file.Close(); err != nil {
		return "", err
	}
	if readErr != nil && readErr != io.EOF && readErr != bufio.ErrBufferFull {
		return "", readErr
	}
	if len(line) < 2 || line[0] != '#' || line[1] != '!' {
		return "", nil
	}
	match := shebangRE.FindStringSubmatch(strings.TrimSpace(string(line)))
	if len(match) != 2 {
		return "", nil
	}
	return normalizeTarget(match[1]), nil
}

func ParsePreference(path string) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var result []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") {
			continue
		}
		target := normalizeTarget(line)
		if target == "" {
			return nil, fmt.Errorf("python-cleaner: invalid python-exec preference %q", line)
		}
		result = append(result, target)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return orderedTargets(result), nil
}

func pythonVersionsInContents(contents string) []string {
	if !strings.Contains(contents, "python") {
		return nil
	}
	matches := pythonPathRE.FindAllStringSubmatch(contents, -1)
	var result []string
	for _, match := range matches {
		result = append(result, match[1])
	}
	sort.Strings(result)
	return uniqueStrings(result)
}

func linkedPythonVersions(path string) ([]string, error) {
	versions, _, err := neededPythonEvidence(path)
	return versions, err
}

func neededPythonEvidence(path string) ([]string, map[string]bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return []string{}, map[string]bool{}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var result []string
	elfPaths := map[string]bool{}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), ";")
		if len(fields) != 6 {
			return nil, nil, fmt.Errorf("python-cleaner: malformed NEEDED.ELF.2 record %q", scanner.Text())
		}
		elfPaths[fields[1]] = true
		for _, needed := range strings.Split(fields[4], ",") {
			if match := libPythonRE.FindStringSubmatch(needed); len(match) == 2 {
				result = append(result, match[1])
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, err
	}
	sort.Strings(result)
	return uniqueStrings(result), elfPaths, nil
}

func flagsWithPrefix(flags []string, prefix string) []string {
	var result []string
	for _, flag := range flags {
		flag = strings.TrimPrefix(flag, "+")
		if strings.HasPrefix(flag, prefix) {
			result = append(result, strings.TrimPrefix(flag, prefix))
		}
	}
	return result
}

func normalizedTargets(values []string) []string {
	var result []string
	for _, value := range values {
		if target := normalizeTarget(value); target != "" {
			result = append(result, target)
		}
	}
	sort.Strings(result)
	return uniqueStrings(result)
}

func orderedTargets(values []string) []string {
	seen := map[string]bool{}
	var result []string
	for _, value := range values {
		target := normalizeTarget(value)
		if target == "" || seen[target] {
			continue
		}
		seen[target] = true
		result = append(result, target)
	}
	return result
}

func normalizeTarget(value string) string {
	value = strings.TrimSpace(strings.TrimPrefix(value, "-"))
	if strings.HasPrefix(value, "python_targets_") {
		value = strings.TrimPrefix(value, "python_targets_")
	}
	if strings.HasPrefix(value, "python_single_target_") {
		value = strings.TrimPrefix(value, "python_single_target_")
	}
	if strings.HasPrefix(value, "python") {
		version := strings.TrimPrefix(value, "python")
		version = strings.ReplaceAll(version, "_", ".")
		if targetVersionRE.MatchString(version) {
			return "python" + strings.ReplaceAll(version, ".", "_")
		}
	}
	return ""
}

func versionTarget(version string) string {
	parts := strings.Split(strings.TrimPrefix(version, "python"), ".")
	if len(parts) < 2 {
		return ""
	}
	return "python" + parts[0] + "_" + parts[1]
}

func uniqueReasons(values []Reason) []Reason {
	sort.Slice(values, func(i, j int) bool {
		if values[i].Kind != values[j].Kind {
			return values[i].Kind < values[j].Kind
		}
		if values[i].Target != values[j].Target {
			return values[i].Target < values[j].Target
		}
		return values[i].Evidence < values[j].Evidence
	})
	result := values[:0]
	for _, value := range values {
		if len(result) == 0 || result[len(result)-1] != value {
			result = append(result, value)
		}
	}
	return result
}

func uniqueStrings(values []string) []string {
	result := values[:0]
	for _, value := range values {
		if len(result) == 0 || result[len(result)-1] != value {
			result = append(result, value)
		}
	}
	return result
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func intersects(left, right []string) bool {
	for _, value := range left {
		if contains(right, value) {
			return true
		}
	}
	return false
}

// Keep VDB order for deterministic diagnostics even when inspection finishes
// out of order. Each job owns exactly one result and never mutates policy.
func inspectConsumers(ctx context.Context, tree *os.Root, pkgs []vdb.Package, db, root string, policy Policy) ([]Consumer, error) {
	consumers := make([]Consumer, len(pkgs))
	errs := make([]error, len(pkgs))
	var workers sync.WaitGroup
	jobs := make(chan int)
	for range min(runtime.GOMAXPROCS(0), 8, len(pkgs)) {
		workers.Go(func() {
			for i := range jobs {
				consumers[i], errs[i] = inspectConsumer(tree, pkgs[i], db, root, policy)
			}
		})
	}
	for i := range pkgs {
		if ctx.Err() != nil {
			break
		}
		jobs <- i
	}
	close(jobs)
	workers.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return consumers, nil
}

func inspectConsumer(tree *os.Root, pkg vdb.Package, vdbRoot, root string, policy Policy) (Consumer, error) {
	if pkg.CP() == "dev-lang/python" || pkg.CP() == "dev-lang/python-exec" || pkg.CP() == "dev-lang/python-exec-conf" {
		return Consumer{}, nil
	}
	enabled := flagsWithPrefix(pkg.Use, "python_targets_")
	single := flagsWithPrefix(pkg.Use, "python_single_target_")
	enabled = append(enabled, single...)
	enabled = normalizedTargets(enabled)
	supported := flagsWithPrefix(pkg.IUse, "python_targets_")
	supported = append(supported, flagsWithPrefix(pkg.IUse, "python_single_target_")...)
	supported = normalizedTargets(supported)
	reasons, err := packageReasons(vdbRoot, root, pkg, policy, enabled, supported)
	if err != nil {
		return Consumer{}, err
	}
	reasons = append(reasons, InspectPayload(tree, pkg, policy.Targets)...)
	if len(reasons) == 0 {
		return Consumer{}, nil
	}
	dependencies, err := packageDependencyCPs(pkg)
	if err != nil {
		return Consumer{}, fmt.Errorf("python-cleaner: parse dependencies for %s: %w", pkg.CPV(), err)
	}
	return Consumer{
		CPV: pkg.CPV(), Atom: pkg.CP() + ":" + pkg.Slot,
		EnabledTargets: enabled, SupportedTargets: supported,
		Dependencies: dependencies, Reasons: reasons,
	}, nil
}
