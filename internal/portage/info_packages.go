package portage

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/atom"
)

// InfoPackages reads profiles/info_pkgs (PMS 4.4). Gentoo also uses
// explicit slots here, for example app-shells/bash:0.
func InfoPackages(root string) ([]string, error) {
	if err := ValidateRepositoryProfiles(root); err != nil {
		return nil, err
	}
	path := filepath.Join(root, "profiles", "info_pkgs")
	fi, err := configInputStat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid package list %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var names []string
	for i, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		a, err := atom.ParsePackageAtom(line)
		if err != nil || a.Category == "" || a.Version != nil || a.Repo != "" || a.SlotOp != atom.SlotOpNone || len(a.UseFlags) != 0 {
			return nil, fmt.Errorf("%s:%d: invalid package name %.96q", path, i+1, line)
		}
		names = append(names, line)
	}
	return names, nil
}
