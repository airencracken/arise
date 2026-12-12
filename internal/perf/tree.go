package perf

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
)

// TreeWorkload selects stress cases from cached ebuild metadata without
// evaluating ebuilds. The generated workload can be reviewed and reused
// unchanged for both sides of a regression comparison.
func TreeWorkload(repo, keyword, arise string, count int) (Workload, error) {
	if count < 1 || keyword == "" || arise == "" {
		return Workload{}, fmt.Errorf("positive count, keyword and Arise path required")
	}
	candidates, name, err := discoverCandidates(repo, keyword)
	if err != nil {
		return Workload{}, err
	}
	w := Workload{Name: name, Warmups: 1, Runs: 3}
	for _, term := range []string{"firefox", "qt", "rust", "python", "lib", "arise-no-such-package-87654321"} {
		// Portage's %@ prefix matches the entire category/package key
		// as a regular expression and disables fuzzy matching.
		w.Cases = append(w.Cases, treeCase(arise, "search-"+term, "search-package-keys",
			[]string{"--search-format=<category>/<name>", "search", term},
			[]string{"--search", "--quiet", "%@" + term}))
	}
	w.Cases = append(w.Cases, rankedPlans(arise, candidates, count)...)
	return w, nil
}

func discoverCandidates(repo, keyword string) ([]treeCandidate, string, error) {
	cache := filepath.Join(repo, "metadata", "md5-cache")
	categories, err := os.ReadDir(cache)
	if err != nil {
		return nil, "", err
	}
	var candidates []treeCandidate
	hash := sha256.New()
	for _, category := range categories {
		if !category.IsDir() || strings.HasPrefix(category.Name(), ".") {
			continue
		}
		files, err := os.ReadDir(filepath.Join(cache, category.Name()))
		if err != nil {
			return nil, "", err
		}
		for _, f := range files {
			if !f.Type().IsRegular() || strings.HasPrefix(f.Name(), ".") {
				continue
			}
			cpv := category.Name() + "/" + f.Name()
			a, err := atom.Parse("=" + cpv)
			if err != nil || a.Version == nil || a.CPV() != cpv {
				return nil, "", fmt.Errorf("invalid cache entry %q", cpv)
			}
			data, err := os.ReadFile(filepath.Join(cache, cpv))
			if err != nil {
				return nil, "", err
			}
			fmt.Fprintf(hash, "%s\x00%x\n", cpv, sha256.Sum256(data))
			if scores, ok := treeScores(string(data), keyword); ok {
				candidates = append(candidates, treeCandidate{cp: a.CP(), cpv: cpv, scores: scores})
			}
		}
	}
	if len(candidates) == 0 {
		return nil, "", fmt.Errorf("no %s candidates in %s", keyword, cache)
	}
	return candidates, fmt.Sprintf("gentoo-%s-%x", keyword, hash.Sum(nil)), nil
}

func rankedPlans(arise string, candidates []treeCandidate, count int) []Case {
	var cases []Case
	seen := map[string]bool{}
	for i, metric := range treeMetrics {
		slices.SortFunc(candidates, func(a, b treeCandidate) int {
			if a.scores[i] != b.scores[i] {
				return b.scores[i] - a.scores[i]
			}
			return strings.Compare(a.cpv, b.cpv)
		})
		picked := 0
		for _, c := range candidates {
			if picked == count || c.scores[i] == 0 {
				break
			}
			if seen[c.cp] {
				continue
			}
			seen[c.cp] = true
			picked++
			target := "=" + c.cpv
			name := fmt.Sprintf("%s-%d-%s", metric, c.scores[i], c.cpv)
			cases = append(cases, treeCase(arise, name, "package-plan",
				[]string{"--json", "--resolver-timeout=25s", "--pretend", "install", target},
				[]string{"--pretend", "--verbose", target}))
		}
	}
	return cases
}

const (
	dependencyNames = iota
	anyOf
	requiredUseTokens
	iuse
	blockers
	slotBindings
)

var treeMetrics = [...]string{
	dependencyNames: "dependency-names", anyOf: "any-of", requiredUseTokens: "required-use-tokens",
	iuse: "iuse", blockers: "blockers", slotBindings: "slot-bindings",
}

type treeCandidate struct {
	cp, cpv string
	scores  [len(treeMetrics)]int
}

// Scores describe literal metadata, including inactive USE branches. They
// are reproducible selection heuristics, not estimates of solver work.
func treeScores(data, keyword string) ([len(treeMetrics)]int, bool) {
	var scores [len(treeMetrics)]int
	var deps []string
	eligible := false
	for line := range strings.SplitSeq(data, "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "KEYWORDS":
			eligible = slices.Contains(strings.Fields(value), keyword)
		case "IUSE":
			scores[iuse] = len(strings.Fields(value))
		case "REQUIRED_USE":
			scores[requiredUseTokens] = len(strings.Fields(value))
		case "BDEPEND", "DEPEND", "RDEPEND", "IDEPEND", "PDEPEND":
			deps = append(deps, value)
		}
	}
	if !eligible {
		return scores, false
	}
	names := map[string]bool{}
	for _, d := range deps {
		for token := range strings.FieldsSeq(d) {
			if token == "||" {
				scores[anyOf]++
			}
			if !strings.Contains(token, "/") {
				continue
			}
			if strings.HasPrefix(token, "!") {
				scores[blockers]++
			}
			head, _, _ := strings.Cut(token, "[")
			if strings.HasSuffix(head, "=") {
				scores[slotBindings]++
			}
			if a, err := atom.Parse(token); err == nil {
				names[a.CP()] = true
			}
		}
	}
	scores[dependencyNames] = len(names)
	return scores, true
}

func treeCase(arise, name, mode string, args, emerge []string) Case {
	command := func(tool, path string, args []string) Command {
		return Command{Tool: tool, Path: path, Args: append([]string{"--color=n"}, args...), Env: []string{"FEATURES=-news"}, VersionArgs: []string{"--version"}}
	}
	return Case{Name: name, Normalize: mode, Arise: command("arise", arise, args), Reference: command("emerge", "emerge", emerge)}
}
