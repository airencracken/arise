package packagequery

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/installedquery"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/dgraph-io/badger/v4"
)

// An explicit CPV is accepted here as shorthand for an exact installed atom.
func selectedCPV(vdbPath, query string) (string, error) {
	a, err := atom.Parse(query)
	if err != nil {
		return "", err
	}
	if a.Version != nil && a.Op == atom.OpNone {
		query = "=" + query
	}
	cpv, err := installedquery.Best(vdbPath, query, nil)
	if err != nil {
		return "", err
	}
	if cpv == "" {
		return "", fmt.Errorf("no installed version found for %s", query)
	}
	return cpv, nil
}

func Belongs(vdbPath string, filePath string) (string, error) {
	owners, err := Owners(vdbPath, []string{filePath})
	if err != nil {
		return "", err
	}
	if len(owners) == 0 {
		return "", fmt.Errorf("no installed package owns the file %q", filePath)
	}
	return owners[0].Package, nil
}

type Ownership struct {
	Package string
	Path    string
}

// Owners returns every installed owner for each requested absolute path or
// basename. Results are deterministic and retain shared-file ownership.
func Owners(vdbPath string, filePaths []string) ([]Ownership, error) {
	categories, err := os.ReadDir(vdbPath)
	if err != nil {
		return nil, fmt.Errorf("could not read installed package database at %s: %w", vdbPath, err)
	}

	var packages []string
	for _, cat := range categories {
		if !cat.IsDir() || !atom.ValidCategoryName(cat.Name()) {
			continue
		}
		pkgs, err := os.ReadDir(filepath.Join(vdbPath, cat.Name()))
		if err != nil {
			return nil, err
		}
		for _, pkg := range pkgs {
			if _, version, err := atom.SplitPF(pkg.Name()); pkg.IsDir() && err == nil && version != "" {
				packages = append(packages, cat.Name()+"/"+pkg.Name())
			}
		}
	}
	paths, names := map[string]bool{}, map[string]bool{}
	for _, path := range filePaths {
		if filepath.IsAbs(path) {
			paths[path] = true
		} else {
			names[path] = true
		}
	}
	// Most CONTENTS files don't even contain the requested substring. Only
	// parse potential hits, and always confirm the actual recorded path.
	var needle []byte
	if len(filePaths) == 1 {
		needle = []byte(filePaths[0])
	}
	workers := min(8, runtime.GOMAXPROCS(0), len(packages))
	hits := make([][]Ownership, workers)
	var wait sync.WaitGroup
	for worker := range workers {
		wait.Go(func() {
			var data bytes.Buffer
			for i := worker; i < len(packages); i += workers {
				cpv := packages[i]
				dir := filepath.Join(vdbPath, cpv)
				if vdb.RequireKnownEAPI(dir) != nil {
					continue
				}
				file, err := os.Open(filepath.Join(dir, "CONTENTS"))
				if err != nil {
					continue
				}
				data.Reset()
				_, err = data.ReadFrom(file)
				file.Close()
				if err != nil || !bytes.Contains(data.Bytes(), needle) {
					continue
				}
				for line := range bytes.SplitSeq(data.Bytes(), []byte{'\n'}) {
					if len(needle) > 0 && !bytes.Contains(line, needle) {
						continue
					}
					e, ok := contents.ParseLine(string(line))
					if ok && (paths[e.Path] || len(names) > 0 && names[filepath.Base(e.Path)]) {
						hits[worker] = append(hits[worker], Ownership{Package: cpv, Path: e.Path})
					}
				}
			}
		})
	}
	wait.Wait()
	var result []Ownership
	for _, rows := range hits {
		result = append(result, rows...)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Package != result[j].Package {
			return result[i].Package < result[j].Package
		}
		return result[i].Path < result[j].Path
	})
	return result, nil
}

func Files(vdbPath string, atomStr string) ([]string, error) {
	entries, err := Contents(vdbPath, atomStr)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		if entry.Type == "obj" {
			files = append(files, entry.Path)
		}
	}
	return files, nil
}

type Content struct {
	Type string
	Path string
}

// Contents returns every recorded object, symlink, and directory for the
// selected installed package.
func Contents(vdbPath string, atomStr string) ([]Content, error) {
	records, err := readContents(vdbPath, atomStr)
	if err != nil {
		return nil, err
	}
	entries := make([]Content, 0, len(records))
	for _, e := range records {
		entries = append(entries, Content{Type: e.Type, Path: e.Path})
	}
	return entries, nil
}

func readContents(vdbPath, query string) ([]contents.Entry, error) {
	cpv, err := selectedCPV(vdbPath, query)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(vdbPath, cpv, "CONTENTS"))
	if err != nil {
		return nil, fmt.Errorf("could not read file list for %s: %w", cpv, err)
	}
	records, err := contents.Parse(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", cpv, err)
	}
	return records, nil
}

type UseRecord struct {
	CPV, CP, Repository        string
	IUSE, Active               string
	UseRecorded, IUSEFromIndex bool
}

func InstalledUse(vdbPath, query string) (UseRecord, error) {
	cpv, err := selectedCPV(vdbPath, query)
	if err != nil {
		return UseRecord{}, err
	}
	a, err := atom.Parse(cpv)
	if err != nil {
		return UseRecord{}, err
	}
	record := UseRecord{CPV: cpv, CP: a.CP()}
	for _, field := range []struct {
		name  string
		value *string
	}{
		{"repository", &record.Repository}, {"IUSE", &record.IUSE}, {"USE", &record.Active},
	} {
		data, err := os.ReadFile(filepath.Join(vdbPath, cpv, field.name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return UseRecord{}, err
		}
		*field.value = strings.TrimSpace(string(data))
		if field.name == "USE" {
			record.UseRecorded = true
		}
	}
	return record, nil
}

// Recover missing declarations only for the selected version and repository.
// With no recorded origin, two possible sources are ambiguous regardless of
// their current repository priorities.
func (r *UseRecord) FillIUSE(db *badger.DB) error {
	if r.IUSE != "" || db == nil {
		return nil
	}
	versions, err := ingest.QueryVersions(db, r.CP)
	if err != nil {
		return err
	}
	var selected *metadata.PackageMetadata
	for _, m := range versions {
		if !m.Complete() || m.Version != "" && m.CPV() != r.CPV || r.Repository != "" && m.Repository != r.Repository {
			continue
		}
		if selected != nil {
			return nil
		}
		selected = m
	}
	if selected != nil && selected.IUSE != "" {
		r.IUSE = selected.IUSE
		r.IUSEFromIndex = true
	}
	return nil
}

func Uses(db *badger.DB, vdbPath, query string) (string, string, error) {
	record, err := InstalledUse(vdbPath, query)
	if err == nil {
		err = record.FillIUSE(db)
	}
	return record.IUSE, record.Active, err
}

func Size(vdbPath string, atomStr string) (int64, error) {
	return SizeAt("/", vdbPath, atomStr)
}

func SizeAt(rootPath, vdbPath, atomStr string) (int64, error) {
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	files, err := Files(vdbPath, atomStr)
	if err != nil {
		return 0, err
	}

	var total int64
	for _, f := range files {
		info, err := root.Lstat(strings.TrimLeft(f, "/"))
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if info.IsDir() {
			continue
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		}
	}

	return total, nil
}

func Check(vdbPath string, atomStr string) ([]string, error) {
	return CheckAt("/", vdbPath, atomStr)
}

func CheckAt(rootPath, vdbPath, atomStr string) ([]string, error) {
	issues, err := CheckDetailsAt(rootPath, vdbPath, atomStr)
	if err != nil {
		return nil, err
	}
	var messages []string
	for _, issue := range issues {
		messages = append(messages, issue.String())
	}
	return messages, nil
}

// FileIssue keeps paths unambiguous even when filenames contain colons.
type FileIssue struct {
	Path    string `json:"path"`
	Problem string `json:"problem"`
}

func (issue FileIssue) String() string { return issue.Path + ": " + issue.Problem }

// CheckDetailsAt checks installed files relative to rootPath.
func CheckDetailsAt(rootPath, vdbPath, atomStr string) ([]FileIssue, error) {
	records, err := readContents(vdbPath, atomStr)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var mismatches []FileIssue
	for _, entry := range records {
		name := strings.TrimLeft(entry.Path, "/")
		if name == "" {
			name = "."
		}
		info, err := root.Lstat(name)
		if err != nil {
			if os.IsNotExist(err) {
				mismatches = append(mismatches, FileIssue{entry.Path, "file missing"})
			} else {
				mismatches = append(mismatches, FileIssue{entry.Path, err.Error()})
			}
			continue
		}
		switch entry.Type {
		case "sym":
			target, err := root.Readlink(name)
			if err != nil || target != entry.LinkTarget {
				mismatches = append(mismatches, FileIssue{entry.Path, "symlink target mismatch"})
			}
			continue
		case "dir":
			if !info.IsDir() {
				mismatches = append(mismatches, FileIssue{entry.Path, "expected directory"})
			}
			continue
		case "fif", "dev":
			if entry.Type == "fif" && info.Mode()&os.ModeNamedPipe == 0 || entry.Type == "dev" && info.Mode()&os.ModeDevice == 0 {
				mismatches = append(mismatches, FileIssue{entry.Path, "file type mismatch"})
			}
			continue
		}
		if !info.Mode().IsRegular() {
			mismatches = append(mismatches, FileIssue{entry.Path, "expected regular file"})
			continue
		}
		mtimeOK := entry.Mtime <= 0 || info.ModTime().Unix() == entry.Mtime

		if !mtimeOK {
			mismatches = append(mismatches, FileIssue{entry.Path, "mtime mismatch"})
		}

		if entry.MD5 != "" {
			computed, err := computeMD5(root, name)
			if err != nil {
				mismatches = append(mismatches, FileIssue{entry.Path, "cannot hash: " + err.Error()})
			} else if computed != entry.MD5 {
				mismatches = append(mismatches, FileIssue{entry.Path, "checksum mismatch"})
			}
		}
	}

	return mismatches, nil
}

func computeMD5(root *os.Root, path string) (string, error) {
	f, err := root.Open(path)
	if err != nil {
		return "", err
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			/* Best effort */
		}
	}()

	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}

	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// Read only through the first significant line. A headerless legacy
// recipe denotes EAPI 0. Never source a file to decide if it is usable.
func recipeEAPI(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("not a regular ebuild: %s", path)
	}
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", err
		}
		line = strings.TrimLeft(strings.TrimSuffix(line, "\n"), " \t")
		if line != "" && line[0] != '#' {
			if level := ebuild.HeaderEAPI(line); level != "" {
				return level, nil
			}
			return "0", nil
		}
		if err == io.EOF {
			return "0", nil
		}
	}
}

func Which(repoDir string, atomStr string) (string, error) {
	a, err := atom.Parse(atomStr)
	if err != nil {
		return "", fmt.Errorf("parsing atom %q: %w", atomStr, err)
	}

	ebuildDir := filepath.Join(repoDir, a.Category, a.Package)

	if a.Version != nil && a.Version.Raw != "" {
		ebuildPath := filepath.Join(ebuildDir, a.Package+"-"+a.Version.Raw+".ebuild")
		level, err := recipeEAPI(ebuildPath)
		if err != nil {
			return "", fmt.Errorf("build recipe not found: %w", err)
		}
		if !eapi.Lookup(level).Known {
			return "", fmt.Errorf("build recipe %s has unsupported EAPI %q", ebuildPath, level)
		}
		return ebuildPath, nil
	}

	entries, err := os.ReadDir(ebuildDir)
	if err != nil {
		return "", fmt.Errorf("reading recipes for %s: %w", a.CP(), err)
	}
	var best *atom.Version
	var selected string
	for _, entry := range entries {
		stem, ok := strings.CutSuffix(entry.Name(), ".ebuild")
		if !ok || entry.IsDir() {
			continue
		}
		version, ok := strings.CutPrefix(stem, a.Package+"-")
		if !ok {
			continue
		}
		parsed, err := atom.ParseVersion(version)
		if err != nil || best != nil && parsed.Compare(best) <= 0 {
			continue
		}
		path := filepath.Join(ebuildDir, entry.Name())
		level, err := recipeEAPI(path)
		if err != nil {
			return "", err
		}
		if eapi.Lookup(level).Known {
			best, selected = parsed, path
		}
	}
	if selected == "" {
		return "", fmt.Errorf("no valid build recipes found for %s", a.CP())
	}
	return selected, nil
}

func List(vdbPath string, pattern string) ([]string, error) {
	var results []string

	categories, err := os.ReadDir(vdbPath)
	if err != nil {
		return nil, fmt.Errorf("reading vdb dir %s: %w", vdbPath, err)
	}

	add := func(category, pf, dir string) {
		cpv := category + "/" + pf
		if strings.Contains(cpv, pattern) && vdb.RequireKnownEAPI(dir) == nil {
			results = append(results, cpv)
		}
	}
	for _, cat := range categories {
		if !cat.IsDir() || !atom.ValidCategoryName(cat.Name()) {
			continue
		}
		base := filepath.Join(vdbPath, cat.Name())
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			pn, version, err := atom.SplitPF(entry.Name())
			if err != nil {
				continue
			}
			dir := filepath.Join(base, entry.Name())
			if version != "" {
				add(cat.Name(), entry.Name(), dir)
				continue
			}
			children, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, child := range children {
				name, version, err := atom.SplitPF(child.Name())
				if child.IsDir() && err == nil && name == pn && version != "" {
					add(cat.Name(), child.Name(), filepath.Join(dir, child.Name()))
				}
			}
		}
	}

	sort.Strings(results)
	return results, nil
}
