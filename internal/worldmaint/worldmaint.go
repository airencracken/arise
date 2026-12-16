package worldmaint

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/arise/internal/walker"
)

type Kind string

const (
	Invalid      Kind = "invalid"
	Duplicate    Kind = "duplicate"
	Moved        Kind = "moved"
	Redundant    Kind = "redundant"
	Unverified   Kind = "unverified"
	Unavailable  Kind = "unavailable"
	Masked       Kind = "masked"
	NotInstalled Kind = "not_installed"
)

type Issue struct {
	Entry       string `json:"entry"`
	Kind        Kind   `json:"kind"`
	Message     string `json:"message"`
	Replacement string `json:"replacement,omitempty"`
}

type Action struct {
	Action string `json:"action"`
	Entry  string `json:"entry"`
	Value  string `json:"value,omitempty"`
	Reason Kind   `json:"reason"`
}

type Report struct {
	Entries []string `json:"entries"`
	Issues  []Issue  `json:"issues"`
	Actions []Action `json:"actions"`
}

type candidate struct {
	cpv, slot, repo, keywords string
}

func Check(worldPath, vdbRoot, repoRoot string, config *portage.Config) (Report, error) {
	return CheckRepositories(worldPath, vdbRoot, []string{repoRoot}, config)
}

func CheckRepositories(worldPath, vdbRoot string, repoRoots []string, config *portage.Config) (Report, error) {
	entries, duplicates, err := readWorld(worldPath)
	if err != nil {
		return Report{}, err
	}
	installed, err := vdb.ScanResolverState(vdbRoot)
	if err != nil {
		return Report{}, err
	}
	installedByCP := make(map[string][]vdb.Package)
	for _, item := range installed {
		cp := item.CP()
		installedByCP[cp] = append(installedByCP[cp], item)
	}
	roots := uniquePaths(repoRoots)
	cacheRoots := make([]string, 0, len(roots))
	for _, root := range roots {
		cacheRoots = append(cacheRoots, filepath.Join(root, "metadata/md5-cache"))
	}
	repositories := walker.RepositoryEntries(cacheRoots, nil)
	var readers []*walker.PackageReader
	moves := make(map[string]string)
	for _, repoRoot := range roots {
		reader, err := walker.NewPackageReader(repoRoot, repositories)
		if err != nil {
			return Report{}, err
		}
		readers = append(readers, reader)
		repoMoves, err := readMoves(repoRoot)
		if err != nil {
			return Report{}, err
		}
		for before, after := range repoMoves {
			moves[before] = after
		}
	}

	available := make(map[string][]walker.SourceVersion)
	report := Report{Entries: append([]string(nil), entries...)}
	plainEntries := make(map[string]bool)
	for _, entry := range entries {
		parsed, parseErr := atom.ParsePackageAtom(entry)
		if parseErr == nil && isPlainCP(parsed) {
			plainEntries[parsed.CP()] = true
		}
	}
	for _, duplicate := range duplicates {
		report.Issues = append(report.Issues, Issue{Entry: duplicate, Kind: Duplicate, Message: fmt.Sprintf("%q appears more than once", duplicate)})
		report.Actions = append(report.Actions, Action{Action: "deduplicate", Entry: duplicate, Reason: Duplicate})
	}
	for _, entry := range entries {
		parsed, parseErr := atom.ParsePackageAtom(entry)
		if parseErr != nil || parsed.Category == "" || parsed.Package == "" {
			message := fmt.Sprintf("%q is not a valid package atom", entry)
			if parseErr != nil {
				message += ": " + parseErr.Error()
			}
			report.Issues = append(report.Issues, Issue{Entry: entry, Kind: Invalid, Message: message})
			report.Actions = append(report.Actions, Action{Action: "remove", Entry: entry, Reason: Invalid})
			continue
		}
		cp := parsed.CP()
		versions, seen := available[cp]
		if !seen {
			for _, reader := range readers {
				items, err := reader.Versions(cp)
				if err != nil {
					return Report{}, err
				}
				versions = append(versions, items...)
			}
			available[cp] = versions
		}
		matchingAvailable, uncertain := matchCandidates(parsed, versions)
		// A verified visible version is sufficient. An unknown version
		// must never supply evidence for dropping or moving a selection.
		visible := hasVisibleCandidate(matchingAvailable, config)
		if uncertain != "" && !visible {
			report.Issues = append(report.Issues, Issue{Entry: entry, Kind: Unverified, Message: fmt.Sprintf("keeping %q because %s", entry, uncertain)})
			continue
		}
		if !isPlainCP(parsed) && plainEntries[parsed.CP()] {
			report.Issues = append(report.Issues, Issue{
				Entry: entry, Kind: Redundant,
				Message: fmt.Sprintf("%q is redundant because %q is already selected", entry, parsed.CP()),
			})
			report.Actions = append(report.Actions, Action{Action: "remove", Entry: entry, Reason: Redundant})
			continue
		}
		matchingInstalled := matchInstalled(parsed, installedByCP[cp])
		if len(matchingAvailable) == 0 {
			if movedCP := moves[parsed.CP()]; movedCP != "" {
				replacement, replacementErr := replaceAtomCP(parsed, movedCP)
				if replacementErr != nil {
					return Report{}, replacementErr
				}
				report.Issues = append(report.Issues, Issue{Entry: entry, Kind: Moved, Replacement: replacement, Message: fmt.Sprintf("%q moved to %q", entry, replacement)})
				report.Actions = append(report.Actions, Action{Action: "replace", Entry: entry, Value: replacement, Reason: Moved})
			} else {
				report.Issues = append(report.Issues, Issue{Entry: entry, Kind: Unavailable, Message: fmt.Sprintf("%q has no available ebuilds", entry)})
				report.Actions = append(report.Actions, Action{Action: "remove", Entry: entry, Reason: Unavailable})
			}
			continue
		}
		if len(matchingInstalled) == 0 {
			report.Issues = append(report.Issues, Issue{Entry: entry, Kind: NotInstalled, Message: fmt.Sprintf("%q is not installed", entry)})
			report.Actions = append(report.Actions, Action{Action: "remove", Entry: entry, Reason: NotInstalled})
			continue
		}
		if !visible {
			report.Issues = append(report.Issues, Issue{Entry: entry, Kind: Masked, Message: fmt.Sprintf("%q has no visible ebuilds", entry)})
			report.Actions = append(report.Actions, Action{Action: "remove", Entry: entry, Reason: Masked})
		}
	}
	sort.SliceStable(report.Issues, func(i, j int) bool {
		if report.Issues[i].Entry == report.Issues[j].Entry {
			return report.Issues[i].Kind < report.Issues[j].Kind
		}
		return report.Issues[i].Entry < report.Issues[j].Entry
	})
	sort.SliceStable(report.Actions, func(i, j int) bool {
		if report.Actions[i].Entry == report.Actions[j].Entry {
			return report.Actions[i].Action < report.Actions[j].Action
		}
		return report.Actions[i].Entry < report.Actions[j].Entry
	})
	return report, nil
}

func uniquePaths(paths []string) []string {
	seen := make(map[string]bool)
	var result []string
	for _, path := range paths {
		path = filepath.Clean(strings.TrimSpace(path))
		if path == "." || seen[path] {
			continue
		}
		seen[path] = true
		result = append(result, path)
	}
	return result
}

func Apply(entries []string, actions []Action) []string {
	values := append([]string(nil), entries...)
	for _, action := range actions {
		switch action.Action {
		case "remove":
			values = removeAll(values, action.Entry)
		case "replace":
			values = removeAll(values, action.Entry)
			values = append(values, action.Value)
		}
	}
	seen := make(map[string]bool)
	result := make([]string, 0, len(values))
	for _, entry := range values {
		if entry == "" || seen[entry] {
			continue
		}
		seen[entry] = true
		result = append(result, entry)
	}
	sort.Strings(result)
	return result
}

func readWorld(path string) ([]string, []string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	var entries, duplicates []string
	seen := make(map[string]bool)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entries = append(entries, line)
		if seen[line] {
			duplicates = append(duplicates, line)
		}
		seen[line] = true
	}
	return entries, duplicates, scanner.Err()
}

func hasVisibleCandidate(candidates []candidate, config *portage.Config) bool {
	for _, pkg := range candidates {
		if config == nil {
			return true
		}
		if config.PackageMaskStatus(pkg.cpv, pkg.slot, pkg.repo).Masked {
			continue
		}
		arch := config.MakeConf["ARCH"]
		if arch == "" || pkg.keywords == "" || config.KeywordAcceptedFor(pkg.cpv, pkg.slot, pkg.repo, pkg.keywords, arch) {
			return true
		}
	}
	return false
}

func readMoves(repoRoot string) (map[string]string, error) {
	commands, err := portage.ReadRepositoryUpdates(repoRoot)
	if err != nil {
		return nil, err
	}
	// Compose only subsequent renames. A -> B followed by B -> C
	// takes A directly to C, but the reverse order leaves A at B.
	result := make(map[string]string)
	for i := len(commands) - 1; i >= 0; i-- {
		cmd := commands[i]
		if cmd.Kind != "move" {
			continue
		}
		to := cmd.Destination
		if next := result[to]; next != "" {
			to = next
		}
		result[cmd.Package] = to
	}
	return result, nil
}

func matchCandidates(rule *atom.Atom, versions []walker.SourceVersion) ([]candidate, string) {
	var result []candidate
	var uncertain string
	for _, v := range versions {
		if rule.Repo != "" && rule.Repo != v.Repository {
			continue
		}
		version, err := atom.ParseVersion(v.Version)
		if err != nil || !rule.MatchesVersion(version) {
			continue
		}
		m := v.Metadata
		if m == nil {
			id := rule.CP() + "-" + v.Version + "::" + v.Repository
			if !eapi.Known(v.EAPI) {
				uncertain = fmt.Sprintf("%s uses unsupported EAPI %q", id, v.EAPI)
			} else if uncertain == "" {
				uncertain = fmt.Sprintf("%s has no verified metadata. Check the ebuild or refresh the repository metadata", id)
			}
			continue
		}
		slot := m.Unknown["SLOT"]
		if portage.PackageAtomMatches(rule.String(), m.CPV(), slot, m.Repository) {
			result = append(result, candidate{cpv: m.CPV(), slot: slot, repo: m.Repository, keywords: m.KEYWORDS})
		}
	}
	return result, uncertain
}

func matchInstalled(rule *atom.Atom, packages []vdb.Package) []vdb.Package {
	var result []vdb.Package
	for _, item := range packages {
		slot := item.Slot
		if item.Subslot != "" {
			slot += "/" + item.Subslot
		}
		if portage.PackageAtomMatches(rule.String(), item.CPV(), slot, item.Repository) {
			result = append(result, item)
		}
	}
	return result
}

func isPlainCP(value *atom.Atom) bool {
	return value != nil && value.Op == atom.OpNone && value.Version == nil && value.Slot == "" && value.Repo == "" && len(value.UseFlags) == 0
}

func replaceAtomCP(value *atom.Atom, replacement string) (string, error) {
	target, err := atom.ParsePackageAtom(replacement)
	if err != nil || !isPlainCP(target) {
		return "", fmt.Errorf("invalid package move target %q", replacement)
	}
	updated := *value
	updated.Category, updated.Package = target.Category, target.Package
	return updated.String(), nil
}

func removeAll(values []string, target string) []string {
	result := values[:0]
	for _, value := range values {
		if value != target {
			result = append(result, value)
		}
	}
	return result
}
