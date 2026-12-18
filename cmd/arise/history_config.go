package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
)

// Presentation belongs to the operator, even when inspecting another ROOT.
// Do not load defaults from the target's emerge log directory or /etc/portage.
func configuredHistoryFormat(mode string) (historyFormat, error) {
	key := "history.format"
	if mode != "list" {
		key = "history." + mode + ".format"
	}
	var paths []string
	if dir, err := os.UserConfigDir(); err == nil && filepath.IsAbs(dir) {
		paths = append(paths, filepath.Join(dir, "arise/arise.conf"))
	}
	paths = append(paths, filepath.Join("/", targetPrefix(), "etc/arise/arise.conf"))
	for _, path := range paths {
		value, line, err := readHistoryPreference(path, key)
		if err != nil {
			return nil, err
		}
		if line != 0 {
			format, err := parseHistoryFormat(value, mode)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %s: %w", path, line, key, err)
			}
			return format, nil
		}
	}
	return nil, nil
}

// Values are literal patterns. Split only the first '=' and leave escapes
// to the same formatter used for the command line.
func readHistoryPreference(path, key string) (string, int, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if os.IsNotExist(err) {
		return "", 0, nil
	}
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, fmt.Errorf("%s: expected a regular configuration file", path)
	}
	const maxSize = 64 << 10
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return "", 0, err
	}
	if len(data) > maxSize {
		return "", 0, fmt.Errorf("%s: configuration exceeds 64 KiB", path)
	}
	var value string
	var line int
	for i, raw := range strings.Split(string(data), "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		name, text, ok := strings.Cut(raw, "=")
		if !ok {
			return "", 0, fmt.Errorf("%s:%d: expected key = value", path, i+1)
		}
		if strings.TrimSpace(name) != key {
			continue
		}
		if line != 0 {
			return "", 0, fmt.Errorf("%s:%d: duplicate %s (first set on line %d)", path, i+1, key, line)
		}
		value, line = strings.TrimSpace(text), i+1
		if strings.IndexFunc(value, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }) >= 0 {
			return "", 0, fmt.Errorf("%s:%d: control character in %s", path, line, key)
		}
	}
	return value, line, nil
}
