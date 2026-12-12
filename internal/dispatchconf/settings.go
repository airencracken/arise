package dispatchconf

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strings"
)

type settingID struct{ section, key string }
type setting struct {
	id     settingID
	line   string
	header string
}

type settings struct {
	lines   []string
	entries []setting
	known   map[settingID]bool
	end     map[string]int
	newline string
}

var (
	assignment  = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_.-]*)[ \t]*=(.*)$`)
	sectionName = regexp.MustCompile(`^\[([A-Za-z0-9_.: -]+)\]$`)
)

// Only recognize independent one-line assignments. This is a text merge,
// never an interpreter for shell, TOML or application-specific syntax.
func parseSettings(data string) (settings, error) {
	s := settings{known: map[settingID]bool{}, end: map[string]int{"": 0}, newline: "\n"}
	if strings.Count(data, "\n") > 50000 {
		return s, fmt.Errorf("too many lines for option review")
	}
	if strings.Contains(data, "\r\n") {
		s.newline = "\r\n"
	}
	if data != "" {
		s.lines = strings.Split(strings.TrimSuffix(data, s.newline), s.newline)
	}
	section, header := "", ""
	for i, raw := range s.lines {
		if strings.ContainsAny(raw, "\r\n") {
			return s, fmt.Errorf("mixed line endings at line %d", i+1)
		}
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if m := sectionName.FindStringSubmatch(line); m != nil {
			section = strings.ToLower(strings.TrimSpace(m[1]))
			if _, exists := s.end[section]; exists {
				return s, fmt.Errorf("ambiguous section at line %d", i+1)
			}
			header = raw
			s.end[section] = i + 1
			continue
		}
		comment := strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";")
		if comment {
			line = strings.TrimSpace(strings.TrimLeft(line, "#;"))
		}
		m := assignment.FindStringSubmatch(line)
		if comment {
			if sectionName.MatchString(line) {
				return s, fmt.Errorf("disabled section at line %d", i+1)
			}
			s.end[section] = i + 1
			if m != nil {
				id := settingID{section, strings.ToLower(m[1])}
				if _, exists := s.known[id]; !exists {
					s.known[id] = false
				}
			}
			continue
		}
		if m == nil || !simpleValue(m[2]) {
			return s, fmt.Errorf("unsupported syntax at line %d", i+1)
		}
		id := settingID{section, strings.ToLower(m[1])}
		if s.known[id] {
			return s, fmt.Errorf("duplicate option at line %d", i+1)
		}
		s.known[id] = true
		s.entries = append(s.entries, setting{id, raw, header})
		s.end[section] = i + 1
	}
	return s, nil
}

func simpleValue(value string) bool {
	value = strings.TrimSpace(value)
	if strings.HasSuffix(value, "\\") || strings.ContainsAny(value, "$\x60") {
		return false
	}
	if len(value) > 0 && (value[0] == '"' || value[0] == '\'') {
		end := strings.IndexByte(value[1:], value[0])
		if end < 0 || value[end] == '\\' {
			return false
		}
		tail := strings.TrimSpace(value[end+2:])
		return tail == "" || strings.HasPrefix(tail, "#") || strings.HasPrefix(tail, ";")
	}
	return !strings.ContainsAny(value, "\"';&|<>(){}")
}

func newOptions(local, incoming, previous string) (settings, []setting, error) {
	current, err := parseSettings(local)
	if err != nil {
		return current, nil, fmt.Errorf("local file: %w", err)
	}
	vendor, err := parseSettings(incoming)
	if err != nil {
		return current, nil, fmt.Errorf("incoming file: %w", err)
	}
	old, err := parseSettings(previous)
	if err != nil {
		return current, nil, fmt.Errorf("previous defaults: %w", err)
	}
	var additions []setting
	for _, item := range vendor.entries {
		// Even a commented-out local key is an explicit choice. Keys present
		// in previous defaults may have been deliberately deleted locally.
		if _, ok := current.known[item.id]; ok {
			continue
		}
		if _, ok := old.known[item.id]; ok {
			continue
		}
		additions = append(additions, item)
	}
	return current, additions, nil
}

func (s settings) add(items []setting) string {
	insert := make(map[int][]string)
	var extra []string
	last := ""
	for _, item := range items {
		if pos, exists := s.end[item.id.section]; exists {
			insert[pos] = append(insert[pos], item.line)
		} else {
			if item.id.section != last {
				extra = append(extra, item.header)
				last = item.id.section
			}
			extra = append(extra, item.line)
		}
	}
	lines := append([]string{}, insert[0]...)
	for i, raw := range s.lines {
		lines = append(lines, raw)
		lines = append(lines, insert[i+1]...)
	}
	lines = append(lines, extra...)
	return strings.Join(lines, s.newline) + s.newline
}

func pickOptions(reader *bufio.Reader, out io.Writer, items []setting) ([]setting, error) {
	var chosen []setting
	for i, item := range items {
		fmt.Fprintf(out, "\n  %s %s\n  Add this option? [y]es  [n]o  [a]ll remaining  [q] cancel ", item.header, item.line)
		choice, err := readChoice(reader, "ynaq")
		if err != nil {
			return nil, err
		}
		switch choice {
		case 'y':
			chosen = append(chosen, item)
		case 'q':
			return nil, nil
		case 'a':
			return append(chosen, items[i:]...), nil
		}
	}
	return chosen, nil
}
