package news

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/gentooling"
)

type Guidance struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Path      string   `json:"path"`
	Revision  int      `json:"revision"`
	Source    string   `json:"source_sha256"`
	Installed []string `json:"installed_conditions,omitempty"`
	Profiles  []string `json:"profile_conditions,omitempty"`
	Keywords  []string `json:"keyword_conditions,omitempty"`
	Steps     []Step   `json:"steps"`
}

type Step struct {
	First   int      `json:"first_line"`
	Last    int      `json:"last_line"`
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Flags   []string `json:"flags,omitempty"`
	Targets []string `json:"targets,omitempty"`
	Actions []string `json:"actions,omitempty"`
	Issue   string   `json:"issue,omitempty"`
}

// UnreadIDs respects Portage unread state and legacy per-article markers.
func UnreadIDs(state gentooling.NewsState) (map[string]bool, error) {
	_, err := os.Stat(state.UnreadPath)
	useMarkers := os.IsNotExist(err)
	if err != nil && !useMarkers {
		return nil, err
	}
	selected := map[string]bool{}
	for _, item := range state.Unread {
		if useMarkers {
			_, err := os.Stat(filepath.Join(filepath.Dir(state.UnreadPath), item.ID))
			if err == nil {
				continue
			}
			if !os.IsNotExist(err) {
				return nil, err
			}
		}
		selected[item.ID] = true
	}
	return selected, nil
}

// Select always intersects the unread list with current relevance. An
// explicit date or ID includes read items so a missed migration can be replayed.
func Select(state gentooling.NewsState, since, id string) ([]Guidance, error) {
	selected, err := UnreadIDs(state)
	if err != nil {
		return nil, err
	}
	superseded := map[string]bool{}
	var result []Guidance
	for _, item := range state.Relevant {
		if len(item.ID) < 11 {
			return nil, fmt.Errorf("invalid news ID %q", item.ID)
		}
		if _, err := time.Parse("2006-01-02", item.ID[:10]); err != nil {
			return nil, err
		}
		if since != "" && item.ID[:10] < since {
			continue
		}
		g, replaces, err := compileItem(item)
		if err != nil {
			return nil, err
		}
		for _, older := range replaces {
			if older < item.ID {
				superseded[older] = true
			}
		}
		if id != "" && item.ID != id {
			continue
		}
		if id == "" && since == "" && !selected[item.ID] {
			continue
		}
		result = append(result, g)
	}
	result = slices.DeleteFunc(result, func(g Guidance) bool { return superseded[g.ID] })
	if id != "" && len(result) == 0 {
		return nil, fmt.Errorf("news item %q is missing, inapplicable, or superseded", id)
	}
	if result == nil {
		return []Guidance{}, nil
	}
	return result, nil
}

func compileItem(item gentooling.NewsItem) (Guidance, []string, error) {
	g := Guidance{ID: item.ID, Title: item.Title, Path: item.Path, Revision: item.Revision, Installed: item.DisplayIfInstalled, Profiles: item.DisplayIfProfile, Keywords: item.DisplayIfKeyword, Steps: []Step{}}
	b, err := os.ReadFile(item.Path)
	if err != nil {
		return g, nil, err
	}
	g.Source = fmt.Sprintf("%x", sha256.Sum256(b))
	header, body, ok := strings.Cut(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n\n")
	if !ok || strings.TrimSpace(body) != item.Body || item.Revision < 1 {
		return g, nil, fmt.Errorf("invalid or changed news item %q", item.ID)
	}
	var replaces []string
	for line := range strings.SplitSeq(header, "\n") {
		if rest, ok := strings.CutPrefix(line, "Supersedes:"); ok {
			replaces = append(replaces, strings.Fields(strings.ReplaceAll(rest, ",", " "))...)
		}
	}
	g.Steps = compileLines(body, strings.Count(header, "\n")+3)
	return g, replaces, nil
}

// Treat every unrecognized line as operator context. Never join shell
// continuations or extract part of a compound command.
func compileLines(body string, first int) []Step {
	var steps []Step
	var manual []string
	start := first
	flush := func() {
		for len(manual) > 0 && strings.TrimSpace(manual[len(manual)-1]) == "" {
			manual = manual[:len(manual)-1]
		}
		if len(manual) > 0 {
			steps = append(steps, Step{First: start, Last: start + len(manual) - 1, Kind: "review", Text: strings.Join(manual, "\n")})
			manual = nil
		}
	}
	continued := false
	for i, line := range strings.Split(body, "\n") {
		n := first + i
		if !continued {
			if step, ok := parseOperation(strings.TrimSpace(line)); ok {
				flush()
				step.First, step.Last, step.Text = n, n, line
				steps = append(steps, step)
				continue
			}
		}
		continued = strings.HasSuffix(strings.TrimSpace(line), "\\")
		if len(manual) == 0 {
			if strings.TrimSpace(line) == "" {
				continue
			}
			start = n
		}
		manual = append(manual, line)
	}
	flush()
	return steps
}

var optionNames = map[byte]string{'a': "ask", 'v': "verbose", 'p': "pretend", '1': "oneshot", 'u': "update", 'D': "deep", 'N': "newuse", 'U': "changed-use", 'n': "noreplace"}

func options(raw string) ([]string, bool) {
	var names []string
	if long, ok := strings.CutPrefix(raw, "--"); ok {
		if long == "depclean" {
			return []string{long}, true
		}
		for _, name := range optionNames {
			if long == name {
				return []string{long}, true
			}
		}
		return nil, false
	}
	if len(raw) < 2 {
		return nil, false
	}
	for i := 1; i < len(raw); i++ {
		name, ok := optionNames[raw[i]]
		if !ok {
			return nil, false
		}
		names = append(names, name)
	}
	return names, true
}

// Whole-token quotes allow comparisons such as '>=cat/pkg-2'. Bare shell
// redirections, expansions, escapes, globs, and quoted fragments fail closed.
func operationTarget(token string) (string, bool) {
	if token == "@world" {
		return token, true
	}
	if len(token) >= 2 && (token[0] == '\'' || token[0] == '"') && token[len(token)-1] == token[0] {
		token = token[1 : len(token)-1]
	} else if strings.ContainsAny(token, "<>") {
		return "", false
	}
	if strings.ContainsAny(token, "$`\\'\"*?[];|&(){}!# \t\r\n") || !strings.Contains(token, "/") {
		return "", false
	}
	a, err := atom.ParsePackageAtom(token)
	if err != nil || a.String() != token || a.SlotOp != "" || len(a.UseFlags) > 0 {
		return "", false
	}
	return token, true
}

func parseOperation(line string) (Step, bool) {
	var step Step
	if strings.HasPrefix(line, "$ ") || strings.HasPrefix(line, "# ") {
		line = strings.TrimSpace(line[2:])
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || fields[0] != "emerge" && fields[0] != "arise" {
		return step, false
	}
	step.Kind = "install"
	for _, field := range fields[1:] {
		if strings.HasPrefix(field, "-") {
			names, ok := options(field)
			if !ok {
				return Step{}, false
			}
			for _, name := range names {
				switch name {
				case "ask", "verbose", "pretend":
				case "depclean":
					step.Kind = "depclean"
				default:
					if !slices.Contains(step.Flags, "--"+name) {
						step.Flags = append(step.Flags, "--"+name)
					}
				}
			}
			continue
		}
		name, ok := operationTarget(field)
		if !ok {
			return Step{}, false
		}
		step.Targets = append(step.Targets, name)
	}
	if step.Kind == "depclean" {
		return step, len(step.Flags) == 0 && len(step.Targets) == 0
	}
	return step, len(step.Targets) > 0
}
