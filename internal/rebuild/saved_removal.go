package rebuild

import (
	"bytes"
	"compress/bzip2"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/gentooling"
)

// SavedRemoval binds a standalone removal to its installed environment.
// Keep only its digest between preview and execution of a large batch.
type SavedRemoval struct {
	path            string
	digest          [sha256.Size]byte
	hooks           []string
	recheckIdentity func() error
}

func readRemovalFile(dir, name string) ([]byte, error) {
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("expected regular file %s", path)
	}
	var input io.Reader = f
	if name == "environment.bz2" {
		input = bzip2.NewReader(f)
	}
	data, err := io.ReadAll(io.LimitReader(input, maxBinaryEnvironmentBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(data) > maxBinaryEnvironmentBytes || bytes.IndexByte(data, 0) >= 0 {
		return nil, fmt.Errorf("invalid or oversized installed file %s", path)
	}
	return data, nil
}

type removalLookup func(string) ([]portage.RepositoryUpdate, error)

// InspectSavedRemoval checks the VDB as data. Never source a snapshot
// (or the stored recipe) to discover its functions during --pretend.
func InspectSavedRemoval(dir, source string, required []string, lookup removalLookup) (*SavedRemoval, error) {
	api, err := vdb.ReadKnownEAPI(dir)
	if err != nil {
		return nil, err
	}
	if !eapi.Lookup(api).Executable || ebuild.HeaderEAPI(source) != api {
		return nil, fmt.Errorf("stored ebuild and installed record need the same executable EAPI")
	}
	raw, err := readRemovalFile(dir, "DEFINED_PHASES")
	if err != nil {
		return nil, err
	}
	declared := map[string]bool{}
	for _, field := range strings.Fields(string(raw)) {
		if field == "-" && strings.TrimSpace(string(raw)) == "-" {
			break
		}
		phase := ebuild.PhaseFunction(field)
		if phase == "" || declared[phase] {
			return nil, fmt.Errorf("invalid DEFINED_PHASES entry %q", field)
		}
		declared[phase] = true
	}
	for _, name := range required {
		if !declared[name] {
			return nil, fmt.Errorf("missing %s in installed DEFINED_PHASES", name)
		}
	}
	data, err := readRemovalFile(dir, "environment.bz2")
	if err != nil {
		return nil, err
	}
	header, framed, err := phaseproto.ParseSavedEnvironmentHeader(data)
	if err != nil {
		return nil, err
	}
	abi, err := readRemovalFile(dir, "ARISE_PHASE_ENV_ABI")
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if header != nil {
		if strings.TrimSpace(string(abi)) != portage.PhaseEnvironmentABI {
			return nil, fmt.Errorf("unsupported installed phase environment ABI")
		}
	} else if err == nil || phaseproto.HasCompleteSavedEnvironment(data) {
		return nil, fmt.Errorf("incomplete or legacy Arise phase environment")
	}
	recheck, err := checkRemovalIdentity(data, dir, api, header == nil, lookup)
	if err != nil {
		return nil, err
	}
	functions := lifecycleFunctionCounts(data)
	plan := &SavedRemoval{path: dir, digest: sha256.Sum256(data), recheckIdentity: recheck}
	for _, name := range []string{"pkg_prerm", "pkg_postrm"} {
		if functions[name] > 1 || (functions[name] == 1) != declared[name] || header != nil && framed[name] != declared[name] {
			return nil, fmt.Errorf("saved %s does not match installed DEFINED_PHASES", name)
		}
		if declared[name] {
			plan.hooks = append(plan.hooks, name)
		}
	}
	return plan, nil
}

// Check simple identity declarations emitted by Arise and Portage.
// The installed database is trusted package-manager state. Matching an
// identity is a consistency check and cannot authenticate arbitrary Bash.
func savedIdentity(data []byte) (map[string]string, error) {
	seen := map[string]string{}
	for line := range bytes.Lines(data) {
		if !bytes.HasPrefix(line, []byte("export ")) && !bytes.HasPrefix(line, []byte("declare ")) {
			continue
		}
		key, value, ok := strings.Cut(strings.TrimSuffix(string(line), "\n"), "=")
		if !ok {
			continue
		}
		name := key[strings.LastIndexByte(key, ' ')+1:]
		if name != "CATEGORY" && name != "PF" && name != "EAPI" {
			continue
		}
		if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		if previous, found := seen[name]; found && previous != value {
			return nil, fmt.Errorf("conflicting saved %s declarations", name)
		}
		seen[name] = value
	}
	if seen["EAPI"] == "" || len(seen) != 1 && (seen["CATEGORY"] == "" || seen["PF"] == "") {
		return nil, fmt.Errorf("missing installed package identity in saved environment")
	}
	return seen, nil
}

// A move renames the VDB directory but leaves the saved shell intact.
// Only require a live repository for a mismatch, and recheck the evidence
// under the mutation lock before executing the original snapshot.
func checkRemovalIdentity(data []byte, dir, api string, unframed bool, lookup removalLookup) (func() error, error) {
	saved, err := savedIdentity(data)
	if err != nil {
		return nil, err
	}
	if saved["EAPI"] != api {
		return nil, fmt.Errorf("saved EAPI does not match installed package")
	}
	// pkgcore deliberately omits both fields from the saved shell.
	// Only accept that format for a matching unframed VDB record.
	if len(saved) == 1 {
		if !unframed {
			return nil, fmt.Errorf("missing Arise package identity in saved environment")
		}
		recheck := func() error {
			if _, err := gentooling.ReadPkgcoreIdentity(dir); err != nil {
				return fmt.Errorf("missing installed package identity in saved environment: %w", err)
			}
			current, err := vdb.ReadKnownEAPI(dir)
			if err != nil || current != api {
				return fmt.Errorf("inconsistent pkgcore EAPI")
			}
			return nil
		}
		return recheck, recheck()
	}
	category, pf := filepath.Base(filepath.Dir(dir)), filepath.Base(dir)
	if saved["CATEGORY"] == category && saved["PF"] == pf {
		return nil, nil
	}
	oldCat, oldPN, version, err := atom.SplitCPV(saved["CATEGORY"] + "/" + saved["PF"])
	if err != nil || version == "" || oldCat != saved["CATEGORY"] || lookup == nil {
		return nil, fmt.Errorf("saved identity does not match installed package")
	}
	raw, err := readRemovalFile(dir, "repository")
	if err != nil {
		return nil, err
	}
	repo := strings.TrimSpace(string(raw))
	if repo == "" {
		return nil, fmt.Errorf("missing repository for saved package move")
	}
	recheck := func() error {
		for key, want := range map[string]string{"CATEGORY": category, "PF": pf, "repository": repo, "EAPI": api} {
			value, err := readRemovalFile(dir, key)
			if err != nil || strings.TrimSpace(string(value)) != want {
				return fmt.Errorf("inconsistent %s for installed package move", key)
			}
		}
		rules, err := lookup(repo)
		if err != nil {
			return fmt.Errorf("check package move: %w", err)
		}
		if portage.MovedPackage(oldCat+"/"+oldPN, rules)+"-"+version != category+"/"+pf {
			return fmt.Errorf("saved identity does not match installed package or repository move")
		}
		return nil
	}
	return recheck, recheck()
}

// Open checks for drift after approval, then gives the worker exactly the
// bytes checked here. Never fall back to sourcing the ebuild for these hooks.
func (p *SavedRemoval) Open(cfg *RebuildConfig) (*InstalledLifecycle, error) {
	data, err := readRemovalFile(p.path, "environment.bz2")
	if err != nil {
		return nil, err
	}
	if sha256.Sum256(data) != p.digest {
		return nil, fmt.Errorf("installed removal environment changed after preview")
	}
	if p.recheckIdentity != nil {
		if err := p.recheckIdentity(); err != nil {
			return nil, err
		}
	}
	life, err := openLifecycle(p.path, cfg, true, data)
	if err != nil {
		return nil, err
	}
	for _, hook := range []string{"pkg_prerm", "pkg_postrm"} {
		expected := slices.Contains(p.hooks, hook)
		if life.environmentPhases[hook] != expected || life.HasPhase(hook) != expected {
			_ = life.Close()
			return nil, fmt.Errorf("installed removal function %s changed after preview", hook)
		}
	}
	life.request.RequiredHooks = p.hooks
	return life, nil
}
