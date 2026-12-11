package vdbrepair

import (
	"crypto/md5"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/vdb"
)

// Include raw bytes, even for damaged files that cannot round-trip through JSON.
func recordDigest(record map[string]string) string {
	var keys []string
	for k := range record {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s:%x\n", k, sha256.Sum256([]byte(record[k])))
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func rejectLinks(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("relative metadata path %q", path)
	}
	for ; path != "/"; path = filepath.Dir(path) {
		fi, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink %q", path)
		}
	}
	return nil
}

func read(path string) (string, error) {
	if err := rejectLinks(path); err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	limit := int64(4 << 20)
	if filepath.Base(path) == "CONTENTS" {
		limit = 128 << 20
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return "", fmt.Errorf("unsafe or oversized metadata %q", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return "", fmt.Errorf("metadata changed while opening %q", path)
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(raw)) != info.Size() {
		return "", fmt.Errorf("metadata size changed for %q", path)
	}
	return string(raw), nil
}

func identity(dir string, pkg vdb.Package) (map[string]string, error) {
	pf := filepath.Base(dir)
	record := make(map[string]string)
	for _, key := range []string{"CATEGORY", "PF", "EAPI", "SLOT", "repository", "COUNTER", "BUILD_TIME", "USE", "IUSE", "CONTENTS", "BUILD_ID", "ARISE_PHASE_ENV_ABI", pf + ".ebuild"} {
		raw, err := read(filepath.Join(dir, key))
		if errors.Is(err, os.ErrNotExist) && (key == "BUILD_ID" || key == "ARISE_PHASE_ENV_ABI" || key == pf+".ebuild") {
			continue
		}
		if err != nil {
			return nil, err
		}
		record[key] = raw
	}
	if len(pkg.EAPI) != 1 || pkg.EAPI[0] < '0' || pkg.EAPI[0] > '9' {
		return nil, fmt.Errorf("unrecognized installed EAPI %q", pkg.EAPI)
	}
	if strings.TrimSpace(record["CATEGORY"]) != pkg.Category || strings.TrimSpace(record["PF"]) != pf || strings.TrimSpace(record["EAPI"]) != pkg.EAPI ||
		strings.TrimSpace(record["repository"]) != pkg.Repository || pkg.Counter <= 0 || pkg.BuildTime <= 0 {
		return nil, fmt.Errorf("missing or inconsistent installed build identity in %q", dir)
	}
	return record, nil
}

func repositoryCache(repo string, pkg vdb.Package, record map[string]string) (map[string]string, error) {
	name, err := read(filepath.Join(repo, "profiles/repo_name"))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) != pkg.Repository {
		return nil, fmt.Errorf("repository name mismatch")
	}
	file := filepath.Base(pkg.CPV()) + ".ebuild"
	ebuild, err := read(filepath.Join(repo, pkg.CP(), file))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ebuild) == "" || record[file] != ebuild {
		return nil, fmt.Errorf("installed and repository ebuilds differ or are missing")
	}
	raw, err := read(filepath.Join(repo, "metadata/md5-cache", pkg.CPV()))
	if err != nil {
		return nil, err
	}
	cache, err := parseCache(raw)
	if err != nil {
		return nil, err
	}
	// _md5_ identifies the cached ebuild, it does not authenticate the repository.
	if cache["_md5_"] != fmt.Sprintf("%x", md5.Sum([]byte(ebuild))) || cache["EAPI"] != pkg.EAPI || cache["SLOT"] != strings.TrimSpace(record["SLOT"]) {
		return nil, fmt.Errorf("cache fingerprint, EAPI or SLOT mismatch")
	}
	return cache, nil
}

func parseCache(raw string) (map[string]string, error) {
	if err := metadata.ValidateBytes([]byte(raw)); err != nil {
		return nil, err
	}
	cache := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSuffix(raw, "\n"), "\n") {
		key, v, ok := strings.Cut(line, "=")
		_, dup := cache[key]
		if !ok || key == "" || strings.TrimSpace(key) != key || dup || key == "_arise_incomplete_metadata_" || !utf8.ValidString(line) {
			return nil, fmt.Errorf("invalid, duplicate or incomplete cache entry %q", key)
		}
		cache[key] = v
	}
	return cache, nil
}

var builtSlot = regexp.MustCompile(`:[a-zA-Z0-9+_.-]+/[a-zA-Z0-9+_.-]+=`)

func (d *Document) replacement(cpv, key, old string, cache map[string]string) (string, error) {
	if d.Backup != "" {
		return read(filepath.Join(d.Backup, cpv, key))
	}
	if builtSlot.MatchString(old) || builtSlot.MatchString(cache[key]) {
		return "", fmt.Errorf("%s contains a built slot binding, use a matching VDB backup", key)
	}
	return cache[key] + "\n", nil
}
