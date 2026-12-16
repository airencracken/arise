package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/airencracken/arise/internal/color"
	"github.com/airencracken/arise/internal/configprotect"
	"github.com/airencracken/arise/internal/eclass"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/preserved"
)

func runInfoQuery(args []string) int {
	if len(args) == 0 {
		packages, err := infoInstalledPackages()
		if err != nil {
			fmt.Fprintf(os.Stderr, "info: %v\n", err)
			if *jsonOutput {
				return 1
			}
		}
		if *jsonOutput {
			return infoSystemJSON(packages)
		}
		runInfo(packages)
		if err != nil {
			return 1
		}
		return 0
	}
	switch args[0] {
	case "--value":
		return runInfoValues(args[1:])
	case "--repositories":
		return runInfoRepositories(args[1:])
	case "--repo-path":
		return runInfoRepoPaths(args[1:])
	case "--repository-config":
		return runInfoRepositoryConfig(args[1:])
	case "--masters":
		return runInfoMasters(args[1:])
	case "--eclasses":
		return runInfoEclasses(args[1:])
	case "--eclass-path":
		return runInfoAssetPaths("eclass", args[1:])
	case "--use-desc":
		return runInfoUseDescriptions(args[1:])
	case "--license-path":
		return runInfoAssetPaths("license", args[1:])
	case "--preserved-libs":
		return runInfoPreservedLibs(args[1:])
	case "--is-protected":
		return runInfoIsProtected(args[1:])
	case "--filter-protected":
		return runInfoFilterProtected(args[1:])
	case "--colors":
		return runInfoColors(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "info: unknown inspection option %q\n", args[0])
		return 2
	}
}

func infoSystemJSON(packages []string) int {
	cfg, code := loadInfoConfig()
	if code != 0 {
		return code
	}
	profile, _ := os.Readlink(filepath.Join(*portageConfigRoot, "make.profile"))
	row := resultFields{
		"version": version, "go_version": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH,
		"installed_packages": nonNilRows(packages),
		"profile":            profile, "profile_stack": nonNilRows(cfg.ProfileParents), "repository": *repoPath,
		"settings": resultFields{"CFLAGS": cfg.CFLAGS, "CXXFLAGS": cfg.CXXFLAGS, "MAKEOPTS": cfg.MAKEOPTS, "CHOST": cfg.MakeConf["CHOST"], "ACCEPT_KEYWORDS": nonNilRows(cfg.ACCEPT_KEYWORDS), "FEATURES": nonNilRows(cfg.FEATURES), "USE": nonNilRows(cfg.USE)},
	}
	st, err := os.Stat(*repoPath)
	row["repository_present"] = err == nil
	if err == nil {
		row["repository_modified"] = st.ModTime()
	}
	return emitResults("info", "system", []resultFields{row}, 0)
}

func runInfoColors(args []string) int {
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "info --colors: does not accept arguments")
		return 2
	}
	palette := color.Palette()
	names := make([]string, 0, len(palette))
	for name := range palette {
		names = append(names, name)
	}
	sort.Strings(names)
	if *jsonOutput {
		var rows []namedResult
		for _, name := range names {
			rows = append(rows, namedResult{name, palette[name]})
		}
		return emitResults("info", "colors", rows, 0)
	}
	for _, name := range names {
		fmt.Printf("%s=%q\n", name, palette[name])
	}
	return 0
}

func configProtectionPolicy() (string, []string, []string, int) {
	cfg, code := loadInfoConfig()
	if code != 0 {
		return "", nil, nil, code
	}
	protect := configprotect.Paths(cfg.MakeConf)
	if targetPrefix() != "" {
		protect = configprotect.PrefixPaths(protect)
	}
	return commandStatePath("/"), protect, strings.Fields(cfg.MakeConf["CONFIG_PROTECT_MASK"]), 0
}

func runInfoIsProtected(paths []string) int {
	if len(paths) == 0 {
		fmt.Fprintln(os.Stderr, "info --is-protected: require at least one absolute path")
		return 2
	}
	root, protect, mask, code := configProtectionPolicy()
	if code != 0 {
		return code
	}
	var rows []resultFields
	found := false
	for _, path := range paths {
		protected, err := configprotect.Protected(root, path, protect, mask)
		if err != nil {
			fmt.Fprintf(os.Stderr, "info --is-protected: %v\n", err)
			return 2
		}
		if *jsonOutput {
			rows = append(rows, resultFields{"path": path, "protected": protected})
		} else if protected {
			fmt.Println(path)
		}
		found = found || protected
	}
	if *jsonOutput {
		return emitResults("info", "is-protected", rows, matchStatus(found))
	}
	return matchStatus(found)
}

func runInfoFilterProtected(args []string) int {
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "info --filter-protected: reads newline-delimited paths from stdin")
		return 2
	}
	root, protect, mask, code := configProtectionPolicy()
	if code != 0 {
		return code
	}
	var rows []resultFields
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		path := scanner.Text()
		protected, err := configprotect.Protected(root, path, protect, mask)
		if err != nil {
			fmt.Fprintf(os.Stderr, "info --filter-protected: %v\n", err)
			return 2
		}
		if protected {
			if *jsonOutput {
				rows = append(rows, resultFields{"path": path})
			} else {
				fmt.Println(path)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "info --filter-protected: %v\n", err)
		return 1
	}
	if *jsonOutput {
		return emitResults("info", "filter-protected", rows, 0)
	}
	return 0
}

func loadInfoConfig() (*portage.Config, int) {
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "info: loading portage config: %v\n", err)
		return nil, 1
	}
	return cfg, 0
}

func loadInfoRepositories() ([]portage.RepoEntry, int) {
	entries, err := portage.EffectiveRepositoryPolicyOrder(*portageConfigRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "info: loading repositories: %v\n", err)
		return nil, 1
	}
	return entries, 0
}

func runInfoValues(names []string) int {
	if len(names) == 0 {
		fmt.Fprintln(os.Stderr, "info --value: require at least one variable")
		return 2
	}
	cfg, code := loadInfoConfig()
	if code != 0 {
		return code
	}
	values := make(map[string]string, len(cfg.MakeConf)+8)
	for name, value := range cfg.MakeConf {
		values[name] = value
	}
	// A portageq-style USE query reports enabled global flags after
	// USE_EXPAND, forces and masks. Keep explicit disables in cfg.USE
	// for the resolver and preserve the raw configuration for other keys.
	var enabled []string
	for _, flag := range cfg.USE {
		if !strings.HasPrefix(flag, "-") {
			enabled = append(enabled, flag)
		}
	}
	sort.Strings(enabled)
	values["USE"] = strings.Join(enabled, " ")
	values["DISTDIR"] = *distfilesDir
	values["PKGDIR"] = *binpkgDir
	values["PORTDIR"] = *repoPath
	values["PORTAGE_CONFIGROOT"] = filepath.Dir(filepath.Dir(*portageConfigRoot))
	values["ROOT"] = commandEnv("ROOT", "/")
	values["EPREFIX"] = targetPrefix()
	values["EROOT"] = commandStatePath("/")
	values["VDB_PATH"] = *vdbDir
	var rows []namedResult
	found := false
	for _, pattern := range names {
		if strings.HasSuffix(pattern, "*") {
			prefix := strings.TrimSuffix(pattern, "*")
			var matches []string
			for name := range values {
				if strings.HasPrefix(name, prefix) {
					matches = append(matches, name)
				}
			}
			sort.Strings(matches)
			for _, name := range matches {
				if *jsonOutput {
					rows = append(rows, namedResult{name, values[name]})
				} else {
					fmt.Printf("%s=%s\n", name, values[name])
				}
				found = true
			}
			continue
		}
		if value, ok := values[pattern]; ok {
			if *jsonOutput {
				rows = append(rows, namedResult{pattern, value})
			} else if len(names) == 1 {
				fmt.Println(value)
			} else {
				fmt.Printf("%s=%s\n", pattern, value)
			}
			found = true
		}
	}
	if *jsonOutput {
		return emitResults("info", "value", rows, matchStatus(found))
	}
	return matchStatus(found)
}

func runInfoRepositories(args []string) int {
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "info --repositories: does not accept arguments")
		return 2
	}
	entries, code := loadInfoRepositories()
	if code != 0 {
		return code
	}
	if *jsonOutput {
		var rows []resultFields
		for _, entry := range entries {
			rows = append(rows, resultFields{"name": entry.Name})
		}
		return emitResults("info", "repositories", rows, 0)
	}
	for _, entry := range entries {
		fmt.Println(entry.Name)
	}
	return 0
}

func repositoryMap() (map[string]portage.RepoEntry, int) {
	entries, code := loadInfoRepositories()
	if code != 0 {
		return nil, code
	}
	result := make(map[string]portage.RepoEntry, len(entries))
	for _, entry := range entries {
		result[entry.Name] = entry
	}
	return result, 0
}

func runInfoRepoPaths(names []string) int {
	if len(names) == 0 {
		fmt.Fprintln(os.Stderr, "info --repo-path: require at least one repository")
		return 2
	}
	repositories, code := repositoryMap()
	if code != 0 {
		return code
	}
	var rows []resultFields
	for _, name := range names {
		entry, ok := repositories[name]
		if !ok {
			fmt.Fprintf(os.Stderr, "info --repo-path: unknown repository %q\n", name)
			return 1
		}
		if *jsonOutput {
			rows = append(rows, resultFields{"name": name, "path": entry.Location})
		} else {
			fmt.Println(entry.Location)
		}
	}
	if *jsonOutput {
		return emitResults("info", "repo-path", rows, 0)
	}
	return 0
}

func runInfoRepositoryConfig(args []string) int {
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "info --repository-config: does not accept arguments")
		return 2
	}
	entries, code := loadInfoRepositories()
	if code != 0 {
		return code
	}
	if *jsonOutput {
		var rows []resultFields
		for _, entry := range entries {
			rows = append(rows, resultFields{"name": entry.Name, "location": entry.Location, "sync_type": entry.SyncType, "sync_uri": entry.SyncURI, "masters": nonNilRows(entry.Masters)})
		}
		return emitResults("info", "repository-config", rows, 0)
	}
	for _, entry := range entries {
		fmt.Printf("[%s]\nlocation = %s\n", entry.Name, entry.Location)
		if entry.SyncType != "" {
			fmt.Printf("sync-type = %s\n", entry.SyncType)
		}
		if entry.SyncURI != "" {
			fmt.Printf("sync-uri = %s\n", entry.SyncURI)
		}
		if len(entry.Masters) > 0 {
			fmt.Printf("masters = %s\n", strings.Join(entry.Masters, " "))
		}
	}
	return 0
}

func runInfoMasters(names []string) int {
	if len(names) == 0 {
		fmt.Fprintln(os.Stderr, "info --masters: require at least one repository")
		return 2
	}
	repositories, code := repositoryMap()
	if code != 0 {
		return code
	}
	var rows []resultFields
	for _, name := range names {
		entry, ok := repositories[name]
		if !ok {
			fmt.Fprintf(os.Stderr, "info --masters: unknown repository %q\n", name)
			return 1
		}
		if *jsonOutput {
			rows = append(rows, resultFields{"name": name, "masters": nonNilRows(entry.Masters)})
		} else {
			fmt.Println(strings.Join(entry.Masters, " "))
		}
	}
	if *jsonOutput {
		return emitResults("info", "masters", rows, 0)
	}
	return 0
}

func runInfoEclasses(names []string) int {
	if len(names) == 0 {
		fmt.Fprintln(os.Stderr, "info --eclasses: require at least one repository")
		return 2
	}
	entries, code := loadInfoRepositories()
	if code != 0 {
		return code
	}
	seen := make(map[string]bool)
	for _, name := range names {
		directories, err := portage.EclassLookupDirectories(entries, name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "info --eclasses: %v\n", err)
			return 1
		}
		for _, directory := range directories {
			files, err := os.ReadDir(directory)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "info --eclasses: %v\n", err)
				return 1
			}
			for _, file := range files {
				stem, ok := strings.CutSuffix(file.Name(), ".eclass")
				if !ok || !eclass.ValidName(stem) {
					continue
				}
				mode := file.Type()
				if mode&os.ModeSymlink != 0 {
					info, err := os.Stat(filepath.Join(directory, file.Name()))
					if os.IsNotExist(err) {
						continue
					}
					if err != nil {
						fmt.Fprintf(os.Stderr, "info --eclasses: %v\n", err)
						return 1
					}
					mode = info.Mode()
				}
				if mode.IsRegular() {
					seen[stem] = true
				}
			}
		}
	}
	result := make([]string, 0, len(seen))
	for name := range seen {
		result = append(result, name)
	}
	sort.Strings(result)
	if *jsonOutput {
		var rows []resultFields
		for _, name := range result {
			rows = append(rows, resultFields{"name": name})
		}
		return emitResults("info", "eclasses", rows, 0)
	}
	fmt.Println(strings.Join(result, " "))
	return 0
}

func runInfoUseDescriptions(args []string) int {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "Usage: arise info --use-desc REPOSITORY [CATEGORY/PACKAGE:]FLAG...")
		return 2
	}
	for _, key := range args[1:] {
		if !portage.ValidUseQuery(key) {
			fmt.Fprintf(os.Stderr, "info --use-desc: expected FLAG or CATEGORY/PACKAGE:FLAG, got %q\n", key)
			return 2
		}
	}
	entries, code := loadInfoRepositories()
	if code != 0 {
		return code
	}
	rows, err := portage.UseDescriptions(entries, args[0], args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "info --use-desc: %v\n", err)
		return 1
	}
	for _, row := range rows {
		if row.Name == "" {
			fmt.Fprintf(os.Stderr, "info --use-desc: no description for %q in %s or its masters\n", row.Query, args[0])
			return 1
		}
	}
	if *jsonOutput {
		return emitResults("info", "use-desc", rows, 0)
	}
	for _, row := range rows {
		fmt.Printf("%s - %s\n", row.Query, row.Description)
		if *verbose {
			fmt.Printf("  %s at %s:%d\n", row.Name, row.Path, row.Line)
		}
	}
	return 0
}

func runInfoAssetPaths(kind string, args []string) int {
	if len(args) < 2 {
		fmt.Fprintf(os.Stderr, "info --%s-path: require a repository and at least one %s\n", kind, kind)
		return 2
	}
	repositories, code := repositoryMap()
	if code != 0 {
		return code
	}
	entry, ok := repositories[args[0]]
	if !ok {
		fmt.Fprintf(os.Stderr, "info --%s-path: unknown repository %q\n", kind, args[0])
		return 1
	}
	directories, err := portage.RepositoryLookupDirectories(mapRepositoryValues(repositories), entry.Name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "info --%s-path: %v\n", kind, err)
		return 1
	}
	lookup := portage.LicensePath
	if kind == "eclass" {
		lookup = infoEclassPath
	}
	var rows []resultFields
	var paths []string
	for _, name := range args[1:] {
		path, err := lookup(directories, name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "info --%s-path: %s: %v\n", kind, entry.Name, err)
			return 1
		}
		if *jsonOutput {
			rows = append(rows, resultFields{"name": name, "path": path})
		} else {
			paths = append(paths, path)
		}
	}
	if *jsonOutput {
		return emitResults("info", kind+"-path", rows, 0)
	}
	for _, path := range paths {
		fmt.Println(path)
	}
	return 0
}

func infoEclassPath(directories []string, name string) (string, error) {
	if !eclass.ValidName(name) {
		return "", fmt.Errorf("invalid name %q", name)
	}
	for _, directory := range directories {
		path := filepath.Join(directory, "eclass", name+".eclass")
		info, err := os.Stat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if info.Mode().IsRegular() {
			return path, nil
		}
	}
	return "", fmt.Errorf("no file for %q in the repository or its masters", name)
}

func mapRepositoryValues(repositories map[string]portage.RepoEntry) []portage.RepoEntry {
	result := make([]portage.RepoEntry, 0, len(repositories))
	for _, entry := range repositories {
		result = append(result, entry)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func runInfoPreservedLibs(args []string) int {
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "info --preserved-libs: does not accept arguments")
		return 2
	}
	libraries, err := preserved.RegisteredLibraries(commandEnv("ROOT", "/"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "info --preserved-libs: %v\n", err)
		return 1
	}
	if *jsonOutput {
		var rows []ownedPath
		for _, library := range libraries {
			rows = append(rows, ownedPath{library.OwningPkg, library.Path})
		}
		return emitResults("info", "preserved-libs", rows, matchStatus(len(rows) > 0))
	}
	for _, library := range libraries {
		fmt.Printf("%s: %s\n", library.OwningPkg, library.Path)
	}
	if len(libraries) == 0 {
		return 1
	}
	return 0
}
