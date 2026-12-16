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

	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
)

// SavedRemoval binds a standalone removal to its installed environment.
// Keep only its digest between preview and execution of a large batch.
type SavedRemoval struct {
	path   string
	digest [sha256.Size]byte
	hooks  []string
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

// InspectSavedRemoval checks the VDB as data. Never source a snapshot
// (or the stored recipe) to discover its functions during --pretend.
func InspectSavedRemoval(dir, source string, required []string) (*SavedRemoval, error) {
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
	if err := checkRemovalIdentity(data, dir, api); err != nil {
		return nil, err
	}
	functions := lifecycleFunctionCounts(data)
	plan := &SavedRemoval{path: dir, digest: sha256.Sum256(data)}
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
func checkRemovalIdentity(data []byte, dir, api string) error {
	want := map[string]string{"CATEGORY": filepath.Base(filepath.Dir(dir)), "PF": filepath.Base(dir), "EAPI": api}
	seen := map[string]bool{}
	for line := range bytes.Lines(data) {
		if !bytes.HasPrefix(line, []byte("export ")) && !bytes.HasPrefix(line, []byte("declare ")) {
			continue
		}
		key, value, ok := strings.Cut(strings.TrimSuffix(string(line), "\n"), "=")
		if !ok {
			continue
		}
		name := key[strings.LastIndexByte(key, ' ')+1:]
		expected, ok := want[name]
		if !ok {
			continue
		}
		if value != expected && value != "'"+expected+"'" && value != "\""+expected+"\"" {
			return fmt.Errorf("saved %s does not match installed package", name)
		}
		seen[name] = true
	}
	if len(seen) != len(want) {
		return fmt.Errorf("missing installed package identity in saved environment")
	}
	return nil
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
