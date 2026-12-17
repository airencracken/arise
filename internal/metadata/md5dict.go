package metadata

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	"strings"
	"sync"
	"unicode/utf8"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/eclass"
	"github.com/airencracken/gentooling"
)

// PMS 14.3 checksums detect stale metadata. They do not authenticate it.
func SourceDigest(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

// ParseMD5Dict accepts only unambiguous, single-line cache assignments.
// Synthetic discovery records must never be used for builds or repairs.
func ParseMD5Dict(raw string) (map[string]string, error) {
	fields := make(map[string]string, 20)
	for line := range strings.SplitSeq(strings.TrimSuffix(raw, "\n"), "\n") {
		key, value, ok := strings.Cut(line, "=")
		_, dup := fields[key]
		if !ok || key == "" || strings.TrimSpace(key) != key || dup || key == "_arise_incomplete_metadata_" || strings.ContainsAny(line, "\r\x00") || !utf8.ValidString(line) {
			return nil, fmt.Errorf("invalid, duplicate or incomplete cache entry %q", key)
		}
		fields[key] = value
	}
	return fields, nil
}

// EclassDigests is scoped to one repository lookup order and one refresh.
// Every entry includes indirect inherits, so thousands of packages can refer
// to the same eclass. Read each selected file just once.
type EclassDigests struct {
	files gentooling.RepositoryFiles
	dirs  []string
	sums  sync.Map
}

func NewEclassDigests(dirs ...string) *EclassDigests {
	return NewEclassDigestsIn(gentooling.RepositoryFiles{}, dirs...)
}

// NewEclassDigestsIn keeps cache and eclass verification in the same target.
func NewEclassDigestsIn(files gentooling.RepositoryFiles, dirs ...string) *EclassDigests {
	return &EclassDigests{files: files, dirs: dirs}
}

func (e *EclassDigests) digest(name string) string {
	fn, ok := e.sums.Load(name)
	if !ok {
		fn, _ = e.sums.LoadOrStore(name, sync.OnceValue(func() string {
			for _, dir := range e.dirs {
				path := filepath.Join(dir, name+".eclass")
				info, err := e.files.Stat(path)
				if os.IsNotExist(err) {
					continue
				}
				if err != nil || !info.Mode().IsRegular() {
					return ""
				}
				data, err := e.files.ReadFile(path)
				if err != nil {
					return ""
				}
				return SourceDigest(data)
			}
			return ""
		}))
	}
	return fn.(func() string)()
}

func (e *EclassDigests) Verify(fields map[string]string) error {
	return VerifyEclasses(fields, e.digest)
}

// VerifyEclasses checks the recorded closure in lookup order. INHERIT is an optional
// list of direct inherits in Portage caches, not a replacement for _eclasses_.
func VerifyEclasses(fields map[string]string, digest func(string) string) error {
	pairs := fields["_eclasses_"]
	seen := map[string]bool{}
	if pairs != "" {
		parts := strings.Split(pairs, "\t")
		if len(parts)%2 != 0 {
			return fmt.Errorf("invalid _eclasses_ pairs")
		}
		for i := 0; i < len(parts); i += 2 {
			name, sum := parts[i], parts[i+1]
			if !eclass.ValidName(name) || seen[name] || len(sum) != md5.Size*2 || digest(name) != sum {
				return fmt.Errorf("invalid or stale cached eclass %q", name)
			}
			seen[name] = true
		}
	}
	for _, key := range []string{"INHERIT", "INHERITED"} {
		for _, name := range strings.Fields(fields[key]) {
			if !seen[name] {
				return fmt.Errorf("missing cached eclass %q", name)
			}
		}
	}
	return nil
}

// ReadMD5Cache returns a miss for unavailable or unverifiable entries.
// The caller must obtain authoritative metadata from the current source.
func (e *EclassDigests) ReadMD5Cache(path string, source []byte, record *PackageMetadata) bool {
	info, err := e.files.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return false
	}
	raw, err := e.files.ReadFile(path)
	if err != nil {
		return false
	}
	fields, err := ParseMD5Dict(string(raw))
	if err != nil || fields["EAPI"] != record.EAPI || atom.ValidateSlot(fields["SLOT"]) != nil || fields["_md5_"] != SourceDigest(source) || e.Verify(fields) != nil {
		return false
	}
	// A matching source digest cannot detect corruption of the cached
	// declarations themselves. Fall back before mutating the record.
	if ValidateSourceExpressions(fields) != nil {
		return false
	}
	names, err := gentooling.CachedEclasses(fields["_eclasses_"], "")
	if err != nil {
		return false
	}
	record.Unknown = fields
	record.INHERITED = strings.Join(names, " ")
	for key, value := range fields {
		record.setField(key, value)
	}
	return record.SLOT != ""
}

// ValidateSourceExpressions checks both cached and freshly sourced metadata.
// Check every branch, leaving profile-dependent questions (IUSE_EFFECTIVE,
// selected USE and satisfiability) to the resolver.
func ValidateSourceExpressions(fields map[string]string) error {
	api := fields["EAPI"]
	if err := depstring.ValidateDeclarations(fields["IUSE"], fields["KEYWORDS"]); err != nil {
		return err
	}
	if err := depstring.ValidateMetadata(nil, api, fields["LICENSE"], fields["RESTRICT"], fields["PROPERTIES"], fields["SRC_URI"], fields["HOMEPAGE"]); err != nil {
		return err
	}
	if raw := fields["REQUIRED_USE"]; raw != "" {
		if _, err := depstring.ParseRequiredUse(raw); err != nil {
			return fmt.Errorf("REQUIRED_USE: %w", err)
		}
	}
	for _, field := range []string{"BDEPEND", "DEPEND", "RDEPEND", "PDEPEND", "IDEPEND"} {
		raw := fields[field]
		if raw == "" {
			continue
		}
		if field == "IDEPEND" && api == "7" {
			return fmt.Errorf("IDEPEND is unavailable in EAPI 7")
		}
		if _, _, err := depstring.ParseSourceDependencies(raw, api, field == "PDEPEND"); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
	}
	return nil
}
