// Package ariseconfig reads Arise preferences independently of Portage policy.
package ariseconfig

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
)

// Option declares a setting the caller understands. Only requested settings
// are returned, so unrelated file contents stay private.
type Option struct {
	Key     string
	Default string
}

type Setting struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Source string `json:"source"`
	Path   string `json:"path,omitempty"`
	Line   int    `json:"line,omitempty"`
}

func (s Setting) Origin() string {
	if s.Path == "" {
		return s.Source
	}
	return fmt.Sprintf("%s:%d", s.Path, s.Line)
}

// Load returns one result per option in caller order. Read each file at most
// once. A key supplied by the user shields its system default, even if the
// user explicitly selects the built-in layout. ROOT belongs to the target
// system and never selects the operator's preferences.
func Load(prefix string, options ...Option) ([]Setting, error) {
	settings := make([]Setting, len(options))
	for i, opt := range options {
		settings[i] = Setting{Key: opt.Key, Value: opt.Default, Source: "builtin"}
	}
	if dir, err := os.UserConfigDir(); err == nil && filepath.IsAbs(dir) {
		if err := apply(settings, "user", filepath.Join(dir, "arise/arise.conf")); err != nil {
			return nil, err
		}
	}
	for _, s := range settings {
		if s.Source == "builtin" {
			if err := apply(settings, "system", filepath.Join("/", prefix, "etc/arise/arise.conf")); err != nil {
				return nil, err
			}
			break
		}
	}
	return settings, nil
}

func apply(settings []Setting, source, path string) error {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s: expected a regular configuration file", path)
	}
	const maxSize = 64 << 10
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return err
	}
	if len(data) > maxSize {
		return fmt.Errorf("%s: configuration exceeds 64 KiB", path)
	}
	// Split only the first '='. Leave escapes and shell metacharacters literal.
	for i, raw := range strings.Split(string(data), "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		name, text, ok := strings.Cut(raw, "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			return fmt.Errorf("%s:%d: expected key = value", path, i+1)
		}
		for j := range settings {
			s := &settings[j]
			if name != s.Key {
				continue
			}
			if s.Source == source {
				return fmt.Errorf("%s:%d: duplicate %s (first set on line %d)", path, i+1, name, s.Line)
			}
			if s.Source != "builtin" {
				continue
			}
			value := strings.TrimSpace(text)
			if strings.IndexFunc(value, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }) >= 0 {
				return fmt.Errorf("%s:%d: control character in %s", path, i+1, name)
			}
			*s = Setting{Key: name, Value: value, Source: source, Path: path, Line: i + 1}
		}
	}
	return nil
}
