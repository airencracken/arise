package portage

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/eprefix"
)

// env-update writes these two incremental variables for the target. Never
// borrow the build host's exported settings when inspecting a mounted system.
func protectionEnvironment(config string, environ []string) (map[string]string, error) {
	var root, prefix string
	for _, entry := range environ {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch key {
		case "ROOT":
			root = value
		case "EPREFIX":
			prefix = value
		}
	}
	if root == "" && prefix == "" {
		// Offline callers supply just the target's etc/portage directory.
		config = filepath.Clean(config)
		etc := filepath.Dir(config)
		if filepath.Base(config) != "portage" || filepath.Base(etc) != "etc" {
			return nil, nil
		}
		root = filepath.Dir(etc)
	} else {
		if root == "" {
			root = "/"
		}
		var err error
		if prefix, err = eprefix.Normalize(prefix); err != nil {
			return nil, err
		}
	}
	target, err := os.OpenRoot(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer target.Close()
	path := filepath.Join(strings.TrimLeft(prefix, "/"), "etc/profile.env")
	values, err := readProtectionEnvironment(target, path)
	if err != nil {
		return nil, fmt.Errorf("portage: read %s: %w", filepath.Join(root, path), err)
	}
	return values, nil
}

func readProtectionEnvironment(root *os.Root, path string) (map[string]string, error) {
	info, err := root.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected regular file")
	}
	f, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, fmt.Errorf("file changed while opening")
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("exceeds 1 MiB")
	}
	values := make(map[string]string)
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "export ") || strings.HasPrefix(line, "export\t") {
			line = strings.TrimSpace(line[len("export"):])
		}
		key, raw, ok := strings.Cut(line, "=")
		if !ok || (key != "CONFIG_PROTECT" && key != "CONFIG_PROTECT_MASK") {
			continue
		}
		raw = strings.TrimSpace(raw)
		if len(raw) > 0 && (raw[0] == '\'' || raw[0] == '"') && (len(raw) < 2 || raw[len(raw)-1] != raw[0]) {
			return nil, fmt.Errorf("unterminated %s", key)
		}
		values[key] = unquote(raw)
	}
	return values, nil
}
