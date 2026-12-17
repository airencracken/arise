package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/gentooling/pmscheck"
)

// Verify the public profile report, direct package query and indexed
// resolver policy against the same independent fixture.
func policyAnswer(r request) (string, error) {
	root, err := pmscheck.MakePolicy(r.EAPI, r.Args)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(root)
	dir := filepath.Join(root, "etc/portage")
	cfg, loadErr := portage.LoadEffectiveConfigWithEnvironment(dir, nil)
	report, inspectErr := portage.InspectProfile(context.Background(), dir)
	if loadErr != nil && inspectErr != nil && strings.Contains(loadErr.Error(), "unsupported profile EAPI") && strings.Contains(inspectErr.Error(), "unsupported profile EAPI") {
		return "reject", nil
	}
	if loadErr != nil || inspectErr != nil {
		return "", fmt.Errorf("load %v, inspect %v", loadErr, inspectErr)
	}
	var system []string
	for _, p := range report.Policies {
		if p.Name == "packages" {
			system = p.Values
		}
	}
	if !slices.Equal(system, cfg.SystemSet) {
		return "", fmt.Errorf("inspection system %v differs from effective system %v", system, cfg.SystemSet)
	}
	const cpv = "cat/pkg-1"
	status := cfg.KeywordStatusFor(cpv, "0", "gentoo", r.Args[1], cfg.MakeConf["ARCH"])
	if !status.Accepted {
		return "hidden", nil
	}
	use := cfg.EffectiveUseForStability(cpv, "0", "gentoo", status.Stable)
	indexed := map[string]bool{}
	cfg.NewUseIndex().Apply("cat/pkg", cpv, "0", "gentoo", status.Stable, func(name string, on bool) { indexed[name] = on })
	var flags []string
	for _, flag := range strings.Fields(r.Args[2]) {
		if use[flag] != indexed[flag] {
			return "", fmt.Errorf("%s differs in use index", flag)
		}
		if use[flag] {
			flags = append(flags, flag)
		}
	}
	slices.Sort(flags)
	return fmt.Sprintf("system=%s stable=%t use=%s", strings.Join(system, ","), status.Stable, strings.Join(flags, ",")), nil
}
