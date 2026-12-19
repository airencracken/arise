package githistory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/distfiles"
	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/metadata"
)

type Evidence struct {
	Commit       string            `json:"commit"`
	Repository   string            `json:"repository"`
	PackageTree  string            `json:"package_tree"`
	ProfilesTree string            `json:"profiles_tree"`
	EclassTree   string            `json:"eclass_tree,omitempty"`
	Ebuild       string            `json:"ebuild_sha256"`
	Cache        string            `json:"cache_sha256,omitempty"`
	Manifest     string            `json:"manifest_sha256,omitempty"`
	Eclasses     map[string]string `json:"eclass_sha256,omitempty"`
	Distfiles    []string          `json:"verified_distfiles"`
}

type Recipe struct {
	Record   *metadata.PackageMetadata
	Evidence Evidence
	manifest []byte
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// HEAD provides the return step. Refuse to silently confuse the committed
// recipe, Manifest or cache with a locally edited version.
func (r Revision) input(path string, active *os.Root, optional bool) ([]byte, error) {
	data, err := r.read(path)
	if optional && errors.Is(err, os.ErrNotExist) {
		data, err = nil, nil
	}
	if err != nil || active == nil {
		return data, err
	}
	f, err := active.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) && data == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || data == nil || info.Size() != int64(len(data)) {
		return nil, fmt.Errorf("%s differs from HEAD", path)
	}
	local, err := io.ReadAll(io.LimitReader(f, maxBlob+1))
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(local, data) {
		return nil, fmt.Errorf("%s differs from HEAD", path)
	}
	return data, nil
}

func (r Revision) Recipe(ctx context.Context, cpv string, active *os.Root) (*Recipe, error) {
	a, err := atom.Parse(cpv)
	if err != nil || a.Version == nil || a.CPV() != cpv {
		return nil, fmt.Errorf("invalid package version %q", cpv)
	}
	name, err := r.input("profiles/repo_name", active, false)
	if err != nil {
		return nil, err
	}
	pin := Evidence{Commit: r.Commit, Repository: strings.TrimSpace(string(name)), Distfiles: []string{}}
	if !atom.ValidRepositoryName(pin.Repository) {
		return nil, errors.New("invalid repository name")
	}
	for path, dest := range map[string]*string{a.CP(): &pin.PackageTree, "profiles": &pin.ProfilesTree, "eclass": &pin.EclassTree} {
		id, err := r.directory(path)
		if err != nil {
			return nil, err
		}
		if !id.IsZero() {
			*dest = id.String()
		}
	}
	source, err := r.input(a.CP()+"/"+a.Package+"-"+a.Version.Raw+".ebuild", active, false)
	if err != nil {
		return nil, err
	}
	pin.Ebuild = digest(source)
	api := ebuild.HeaderEAPI(string(source))
	if !eapi.Lookup(api).Executable {
		return nil, fmt.Errorf("unsupported source EAPI %q", api)
	}
	raw, err := r.input("metadata/md5-cache/"+cpv, active, true)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		raw, err = literalMetadata(source)
		if err != nil {
			return nil, err
		}
	} else {
		pin.Cache = digest(raw)
	}
	fields, err := metadata.ParseMD5Dict(string(raw))
	if err != nil {
		return nil, err
	}
	if fields["EAPI"] != api || atom.ValidateSlot(fields["SLOT"]) != nil {
		return nil, errors.New("inconsistent EAPI or invalid SLOT")
	}
	if pin.Cache != "" {
		if fields["_md5_"] != metadata.SourceDigest(source) {
			return nil, errors.New("stale ebuild cache")
		}
		pin.Eclasses = map[string]string{}
		err = metadata.VerifyEclasses(fields, func(name string) string {
			if ctx.Err() != nil {
				return ""
			}
			body, err := r.input("eclass/"+name+".eclass", active, false)
			if err != nil {
				return ""
			}
			pin.Eclasses[name] = digest(body)
			return metadata.SourceDigest(body)
		})
		if err != nil {
			return nil, err
		}
	}
	if err := metadata.ValidateSourceExpressions(fields); err != nil {
		return nil, err
	}
	record, err := metadata.ParseCacheEntry(cpv, raw)
	if err != nil {
		return nil, err
	}
	record.Repository = pin.Repository
	manifest, err := r.input(a.CP()+"/Manifest", active, true)
	if err != nil {
		return nil, err
	}
	if manifest != nil {
		pin.Manifest = digest(manifest)
	}
	return &Recipe{Record: record, Evidence: pin, manifest: manifest}, ctx.Err()
}

// No shell evaluation. Uncached recipes must consist entirely of comments
// and single-line, literal metadata assignments. Reject unknown statements.
var assignment = regexp.MustCompile("^(EAPI|DESCRIPTION|HOMEPAGE|LICENSE|SLOT|KEYWORDS|IUSE|REQUIRED_USE|RESTRICT|PROPERTIES|SRC_URI|BDEPEND|DEPEND|RDEPEND|PDEPEND|IDEPEND)=(?:\"([^\"$`\\\\]*)\"|'([^']*)'|([a-zA-Z0-9_./+:-]+))$")

func literalMetadata(source []byte) ([]byte, error) {
	var out strings.Builder
	for line := range strings.SplitSeq(string(source), "\n") {
		line = strings.Trim(line, " \t")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := assignment.FindStringSubmatch(line)
		if m == nil {
			return nil, errors.New("dynamic or unsupported ebuild requires a matching committed md5-cache entry")
		}
		fmt.Fprintf(&out, "%s=%s%s%s\n", m[1], m[2], m[3], m[4])
	}
	return []byte(out.String()), nil
}

func (r *Recipe) CheckFiles(ctx context.Context, dir string, use map[string]bool) (Evidence, error) {
	m := r.Record
	files, err := distfiles.PlanForEAPI(bytes.NewReader(r.manifest), m.SRC_URI, use, m.EAPI)
	if err != nil {
		return Evidence{}, err
	}
	pin := r.Evidence
	for _, file := range files {
		if err := distfiles.VerifyContext(ctx, filepath.Join(dir, file.Name), file); err != nil {
			return Evidence{}, err
		}
		pin.Distfiles = append(pin.Distfiles, file.Name)
	}
	return pin, ctx.Err()
}
