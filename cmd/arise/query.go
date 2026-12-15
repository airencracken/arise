package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/installedquery"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/packagequery"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/repositoryquery"
	"github.com/airencracken/arise/internal/virtualquery"
)

func runQuery(cmdArgs []string, dbPath string) int {
	if len(cmdArgs) > 0 && cmdArgs[0] == "--ebuild" {
		path, err := ebuildPath(cmdArgs[1:], dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "query --ebuild: %v\n", err)
			return 1
		}
		if *jsonOutput {
			return emitResults("query", "ebuild", []resultFields{{"path": path}}, 0)
		}
		fmt.Println(path)
		return 0
	}
	if len(cmdArgs) > 0 && cmdArgs[0] == "--best-visible" {
		return runBestVisibleQuery(cmdArgs[1:], dbPath)
	}
	if len(cmdArgs) > 0 && cmdArgs[0] == "--all-best-visible" {
		if len(cmdArgs) != 1 {
			fmt.Fprintln(os.Stderr, "query --all-best-visible: does not accept package atoms")
			return 2
		}
		return runAllBestVisibleQuery(dbPath)
	}
	if len(cmdArgs) > 0 && cmdArgs[0] == "--expand-virtual" {
		if len(cmdArgs) != 2 {
			fmt.Fprintln(os.Stderr, "query --expand-virtual: require exactly one package atom")
			return 2
		}
		cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "query --expand-virtual: loading portage config: %v\n", err)
			return 1
		}
		providers, err := virtualquery.Expand(cfg, cmdArgs[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "query --expand-virtual: %v\n", err)
			return 2
		}
		if *jsonOutput {
			var rows []packageResult
			for _, provider := range providers {
				rows = append(rows, packageResult{Atom: provider})
			}
			return emitResults("query", "expand-virtual", rows, 0)
		}
		for _, provider := range providers {
			fmt.Println(provider)
		}
		return 0
	}
	if len(cmdArgs) > 0 && (cmdArgs[0] == "--metadata" || strings.HasPrefix(cmdArgs[0], "--metadata=")) {
		return runMetadataQuery(cmdArgs, dbPath)
	}
	allVersions := false
	if len(cmdArgs) > 0 && cmdArgs[0] == "--versions" {
		allVersions = true
		cmdArgs = cmdArgs[1:]
	}
	if len(cmdArgs) == 0 {
		fmt.Fprintf(os.Stderr, "query: missing package atom argument\n")
		return 2
	}
	a, err := atom.Parse(cmdArgs[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "query: parsing atom %q: %v\n", cmdArgs[0], err)
		return 2
	}

	if len(cmdArgs) != 1 || len(a.UseFlags) != 0 {
		fmt.Fprintln(os.Stderr, "query: expected one repository atom without USE dependencies")
		return 2
	}
	db, err := ingest.OpenReadOnlyDB(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "query: open db: %v\n", err)
		return 1
	}
	defer db.Close()

	query := cmdArgs[0]
	if a.Version != nil && a.Op == atom.OpNone {
		query = "=" + query
	}
	records, err := repositoryquery.Visible(db, nil, query)
	if err != nil {
		fmt.Fprintf(os.Stderr, "query: %v\n", err)
		return 1
	}
	if *jsonOutput {
		if allVersions {
			return queryVersionsJSON("versions", records, matchStatus(len(records) > 0))
		}
		var rows []resultFields
		if len(records) > 0 {
			m := records[len(records)-1]
			rows = append(rows, resultFields{"cpv": m.CPV(), "repository": m.Repository, "description": m.DESCRIPTION, "homepage": m.HOMEPAGE, "license": m.LICENSE})
		}
		return emitResults("query", "package", rows, matchStatus(len(rows) > 0))
	}
	if len(records) == 0 {
		if !allVersions {
			fmt.Printf("package %s not found\n", cmdArgs[0])
		}
		return 1
	}
	if allVersions {
		for _, m := range records {
			fmt.Printf("%s::%s\n", m.CPV(), m.Repository)
		}
		return 0
	}
	m := records[len(records)-1]
	fmt.Printf("package: %s/%s-%s\n", m.Category, m.Package, m.Version)
	fmt.Printf("  description: %s\n", m.DESCRIPTION)
	fmt.Printf("  homepage:    %s\n", m.HOMEPAGE)
	fmt.Printf("  license:     %s\n", m.LICENSE)
	return 0
}

func runBestVisibleQuery(atoms []string, dbPath string) int {
	queryType := "ebuild"
	filtered := atoms[:0]
	for _, argument := range atoms {
		if strings.HasPrefix(argument, "--type=") {
			queryType = strings.TrimPrefix(argument, "--type=")
			continue
		}
		filtered = append(filtered, argument)
	}
	atoms = filtered
	if len(atoms) == 0 {
		fmt.Fprintln(os.Stderr, "query --best-visible: require at least one package atom")
		return 2
	}
	if queryType == "installed" {
		return printBestMatches("query", "best-visible", atoms, func(query string) (string, error) { return installedquery.Best(*vdbDir, query, nil) })
	}
	if queryType == "binary" {
		index, err := binpkg.ReadPackagesIndex(filepath.Join(*binpkgDir, "Packages"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "query --best-visible: %v\n", err)
			return 1
		}
		cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "query --best-visible: loading portage config: %v\n", err)
			return 1
		}
		return printBestMatches("query", "best-visible", atoms, func(query string) (string, error) {
			entry, err := repositoryquery.BestBinary(index, cfg, query)
			return entry["CPV"], err
		})
	}
	if queryType != "ebuild" {
		fmt.Fprintf(os.Stderr, "query --best-visible: unknown type %q; expected ebuild, binary, or installed\n", queryType)
		return 2
	}
	db, err := ingest.OpenReadOnlyDB(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "query --best-visible: open db: %v\n", err)
		return 1
	}
	defer db.Close()
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "query --best-visible: loading portage config: %v\n", err)
		return 1
	}
	return printBestMatches("query", "best-visible", atoms, func(query string) (string, error) {
		best, err := repositoryquery.BestVisible(db, cfg, query)
		if best == nil {
			return "", err
		}
		return best.CPV(), err
	})
}

func queryVersionsJSON(mode string, records []*metadata.PackageMetadata, status int) int {
	rows := make([]packageResult, 0, len(records))
	for _, m := range records {
		rows = append(rows, packageResult{CPV: m.CPV(), Repository: m.Repository})
	}
	return emitResults("query", mode, rows, status)
}

func runAllBestVisibleQuery(dbPath string) int {
	db, err := ingest.OpenReadOnlyDB(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "query --all-best-visible: open db: %v\n", err)
		return 1
	}
	defer db.Close()
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "query --all-best-visible: loading portage config: %v\n", err)
		return 1
	}
	records, err := repositoryquery.AllBestVisible(db, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "query --all-best-visible: %v\n", err)
		return 1
	}
	if *jsonOutput {
		return queryVersionsJSON("all-best-visible", records, 0)
	}
	for _, record := range records {
		fmt.Println(record.CPV())
	}
	return 0
}

func runMetadataQuery(args []string, dbPath string) int {
	var keys []string
	switch {
	case args[0] == "--metadata":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "query --metadata: require comma-separated keys and one package atom")
			return 2
		}
		keys = splitMetadataKeys(args[1])
		args = args[2:]
	default:
		keys = splitMetadataKeys(strings.TrimPrefix(args[0], "--metadata="))
		args = args[1:]
	}
	queryType := "ebuild"
	filtered := args[:0]
	for _, argument := range args {
		if strings.HasPrefix(argument, "--type=") {
			queryType = strings.TrimPrefix(argument, "--type=")
			continue
		}
		filtered = append(filtered, argument)
	}
	args = filtered
	if len(keys) == 0 || len(args) != 1 {
		fmt.Fprintln(os.Stderr, "query --metadata: require metadata keys and exactly one package atom")
		return 2
	}
	if queryType == "installed" {
		return runInstalledMetadataQuery(keys, args[0])
	}
	if queryType == "binary" {
		return runBinaryMetadataQuery(keys, args[0])
	}
	if queryType != "ebuild" {
		fmt.Fprintf(os.Stderr, "query --metadata: unknown type %q; expected ebuild, binary, or installed\n", queryType)
		return 2
	}
	db, err := ingest.OpenReadOnlyDB(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "query --metadata: open db: %v\n", err)
		return 1
	}
	defer db.Close()
	rule, parseErr := atom.ParsePackageAtom(args[0])
	if parseErr != nil {
		fmt.Fprintf(os.Stderr, "query --metadata: %v\n", parseErr)
		return 2
	}
	var record *metadata.PackageMetadata
	if rule.Version != nil {
		record, err = repositoryquery.BestMatching(db, args[0])
	} else {
		var cfg *portage.Config
		cfg, err = portage.LoadEffectiveConfig(*portageConfigRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "query --metadata: loading portage config: %v\n", err)
			return 1
		}
		record, err = repositoryquery.BestVisible(db, cfg, args[0])
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "query --metadata: %v\n", err)
		return 2
	}
	if record == nil {
		if *jsonOutput {
			return emitResults("query", "metadata", []namedResult{}, 1)
		}
		return 1
	}
	var values []string
	for _, key := range keys {
		value, ok := repositoryMetadataValue(record, key)
		if !ok {
			fmt.Fprintf(os.Stderr, "query --metadata: unsupported key %q\n", key)
			return 2
		}
		values = append(values, value)
	}
	return printMetadata(keys, values)
}

func runInstalledMetadataQuery(keys []string, query string) int {
	best, err := installedquery.Best(*vdbDir, query, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "query --metadata: %v\n", err)
		return 2
	}
	if best == "" {
		if *jsonOutput {
			return emitResults("query", "metadata", []namedResult{}, 1)
		}
		return 1
	}
	parsed, err := atom.Parse(best)
	if err != nil || parsed.Version == nil {
		return 1
	}
	directory := filepath.Join(*vdbDir, parsed.Category, parsed.Package+"-"+parsed.Version.Raw)
	var values []string
	for _, key := range keys {
		key = strings.ToUpper(key)
		if !repositoryMetadataKeySupported(key) {
			fmt.Fprintf(os.Stderr, "query --metadata: unsupported key %q\n", key)
			return 2
		}
		if key == "INHERIT" {
			key = "INHERITED"
		}
		value, err := os.ReadFile(filepath.Join(directory, key))
		if err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "query --metadata: read %s: %v\n", key, err)
			return 1
		}
		values = append(values, strings.TrimSpace(string(value)))
	}
	return printMetadata(keys, values)
}

func runBinaryMetadataQuery(keys []string, query string) int {
	index, err := binpkg.ReadPackagesIndex(filepath.Join(*binpkgDir, "Packages"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "query --metadata: %v\n", err)
		return 1
	}
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "query --metadata: loading portage config: %v\n", err)
		return 1
	}
	entry, err := repositoryquery.BestBinaryMetadata(index, cfg, query)
	if err != nil {
		fmt.Fprintf(os.Stderr, "query --metadata: %v\n", err)
		return 2
	}
	if entry == nil {
		if *jsonOutput {
			return emitResults("query", "metadata", []namedResult{}, 1)
		}
		return 1
	}
	values := make([]string, 0, len(keys))
	for _, key := range keys {
		key = strings.ToUpper(key)
		switch key {
		case "INHERIT":
			key = "INHERITED"
		case "REPOSITORY":
			if entry["repository"] != "" {
				key = "repository"
			}
		case "CPV", "USE", "IUSE_EFFECTIVE", "BUILD_ID", "BUILD_TIME", "CHOST", "CBUILD", "ARCH", "ABI", "PATH", "SIZE", "SHA512", "BLAKE2B":
		default:
			if !repositoryMetadataKeySupported(key) {
				fmt.Fprintf(os.Stderr, "query --metadata: unsupported key %q\n", key)
				return 2
			}
		}
		values = append(values, entry[key])
	}
	return printMetadata(keys, values)
}

func printMetadata(keys, values []string) int {
	if *jsonOutput {
		rows := make([]namedResult, len(keys))
		for i, key := range keys {
			rows[i] = namedResult{key, values[i]}
		}
		return emitResults("query", "metadata", rows, 0)
	}
	fmt.Println(strings.Join(values, "\n"))
	return 0
}

func splitMetadataKeys(value string) []string {
	return strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
}

func repositoryMetadataValue(record *metadata.PackageMetadata, key string) (string, bool) {
	values := map[string]string{
		"BDEPEND": record.BDEPEND, "DEFINED_PHASES": record.DEFINED_PHASES,
		"DEPEND": record.DEPEND, "DESCRIPTION": record.DESCRIPTION, "EAPI": record.EAPI,
		"HOMEPAGE": record.HOMEPAGE, "IDEPEND": record.IDEPEND, "INHERIT": record.INHERITED,
		"INHERITED": record.INHERITED, "IUSE": record.IUSE, "KEYWORDS": record.KEYWORDS,
		"LICENSE": record.LICENSE, "PDEPEND": record.PDEPEND, "PROPERTIES": record.PROPERTIES,
		"RDEPEND": record.RDEPEND, "REQUIRED_USE": record.REQUIRED_USE, "RESTRICT": record.RESTRICT,
		"SLOT": record.SLOT, "SRC_URI": record.SRC_URI,
	}
	value, ok := values[strings.ToUpper(key)]
	return value, ok
}

func repositoryMetadataKeySupported(key string) bool {
	_, ok := repositoryMetadataValue(&metadata.PackageMetadata{}, key)
	return ok
}

// ebuildPath uses the same visibility and repository precedence as
// --best-visible. Offline lookup is explicit so a missing index cannot
// silently turn a visible query into a lookup of an unkeyworded live build.
func ebuildPath(args []string, dbPath string) (string, error) {
	mode := ""
	if len(args) == 2 && (args[0] == "--local" || args[0] == "--include-masked") {
		mode, args = args[0], args[1:]
	}
	if len(args) != 1 {
		return "", fmt.Errorf("expected [--local|--include-masked] ATOM")
	}
	query := args[0]
	rule, err := atom.Parse(query)
	if err != nil {
		return "", err
	}
	if len(rule.UseFlags) != 0 || rule.Category == "" {
		return "", fmt.Errorf("expected category/package without USE dependencies")
	}
	if mode == "--local" {
		if rule.Repo != "" || rule.Slot != "" || rule.Op != atom.OpNone && rule.Op != atom.OpEq {
			return "", fmt.Errorf("--local requires a package name or exact version")
		}
		return packagequery.Which(*repoPath, query)
	}
	if rule.Version != nil && rule.Op == atom.OpNone {
		query = "=" + query
	}
	db, err := ingest.OpenReadOnlyDB(dbPath)
	if err != nil {
		return "", fmt.Errorf("open index (use --local for raw lookup under --repo): %w", err)
	}
	defer db.Close()
	var cfg *portage.Config
	if mode != "--include-masked" {
		cfg, err = portage.LoadEffectiveConfig(*portageConfigRoot)
		if err != nil {
			return "", err
		}
	}
	best, err := repositoryquery.BestVisible(db, cfg, query)
	if err != nil {
		return "", err
	}
	if best == nil {
		return "", fmt.Errorf("no matching ebuild for %s", query)
	}
	repo := best.RepositoryPath
	if repo == "" {
		repo = *repoPath
	}
	return packagequery.Which(repo, best.CPV())
}
