// Package moveinst checks and applies Gentoo repository package move updates
// to the installed package database.
package moveinst

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	eapis "github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
	"golang.org/x/sys/unix"
)

var dependencyKeys = []string{"BDEPEND", "DEPEND", "IDEPEND", "PDEPEND", "RDEPEND"}
var writeMetadata = writeAtomic

type Repository struct {
	Name   string
	Root   string
	Master bool
}

type Command = portage.RepositoryUpdate

type Issue struct {
	CPV     string `json:"cpv"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

type Action struct {
	RenameEbuild bool              `json:"rename_ebuild,omitempty"`
	CPV          string            `json:"cpv"`
	ResultCPV    string            `json:"result_cpv"`
	From         string            `json:"from"`
	To           string            `json:"to"`
	Files        map[string]string `json:"files"`
	Reasons      []string          `json:"reasons"`
}

type Report struct {
	Issues  []Issue  `json:"issues"`
	Actions []Action `json:"actions"`
}

type ApplyConfig struct {
	RootDir, VDBRoot, JournalDir string
}

// PendingMoves identifies installed names covered by repository moves.
// A destination is a hint only. Check must still validate collisions and
// dependency rewrites before any repair.
func PendingMoves(packages []vdb.Package, repositories []Repository) (map[string]string, error) {
	commands, master, err := loadCommands(repositories)
	if err != nil {
		return nil, err
	}
	moves := map[string]string{}
	for _, pkg := range packages {
		if pkg.EAPI != "" && !eapis.Lookup(pkg.EAPI).Known {
			return nil, fmt.Errorf("moveinst: %s has unsupported EAPI %q", pkg.CPV(), pkg.EAPI)
		}
		rules, ok := commands[pkg.Repository]
		if !ok {
			rules = commands[master]
		}
		cp := pkg.CP()
		for _, rule := range rules {
			if rule.Kind == "move" && rule.Package == cp {
				cp = rule.Destination
			}
		}
		if cp != pkg.CP() {
			moves[pkg.CPV()] = cp
		}
	}
	return moves, nil
}

func Check(vdbRoot string, repositories []Repository) (Report, error) {
	commands, master, err := loadCommands(repositories)
	if err != nil {
		return Report{}, err
	}
	packages, err := vdb.ScanResolverState(vdbRoot)
	if err != nil {
		return Report{}, err
	}
	var report Report
	for _, pkg := range packages {
		if pkg.EAPI != "" && !eapis.Lookup(pkg.EAPI).Known {
			return Report{}, fmt.Errorf("moveinst: %s has unsupported EAPI %q", pkg.CPV(), pkg.EAPI)
		}
		rules := commands[pkg.Repository]
		if _, configured := commands[pkg.Repository]; !configured {
			rules = commands[master]
		}
		action, changed, err := checkPackage(vdbRoot, pkg, rules)
		if err != nil {
			return Report{}, err
		}
		if !changed {
			continue
		}
		if action.From != action.To {
			if target, statErr := os.Stat(action.To); statErr == nil && target.IsDir() {
				sourceBuild, sourceErr := os.ReadFile(filepath.Join(action.From, "BUILD_TIME"))
				targetBuild, targetErr := os.ReadFile(filepath.Join(action.To, "BUILD_TIME"))
				if sourceErr == nil && targetErr == nil && strings.TrimSpace(string(sourceBuild)) != "" &&
					strings.TrimSpace(string(sourceBuild)) == strings.TrimSpace(string(targetBuild)) {
					delete(action.Files, "CATEGORY")
					delete(action.Files, "PF")
					action.To, action.ResultCPV = action.From, action.CPV
					action.Reasons = metadataReasons(action)
					if len(action.Files) == 0 {
						continue
					}
				} else {
					return Report{}, fmt.Errorf("moveinst: target VDB entry already exists: %s", action.To)
				}
			} else if statErr != nil && !os.IsNotExist(statErr) {
				return Report{}, statErr
			}
		}
		action.RenameEbuild, err = savedRecipeRename(action)
		if err != nil {
			return Report{}, err
		}
		report.Actions = append(report.Actions, action)
		for _, reason := range action.Reasons {
			report.Issues = append(report.Issues, Issue{CPV: pkg.CPV(), Kind: reasonKind(reason), Message: reason})
		}
	}
	sort.Slice(report.Actions, func(i, j int) bool { return report.Actions[i].CPV < report.Actions[j].CPV })
	sort.Slice(report.Issues, func(i, j int) bool {
		if report.Issues[i].CPV == report.Issues[j].CPV {
			return report.Issues[i].Message < report.Issues[j].Message
		}
		return report.Issues[i].CPV < report.Issues[j].CPV
	})
	return report, nil
}

// Some old VDB entries have no saved ebuild. If present, its filename
// follows PF even when the package directory changes category as well.
func savedRecipeRename(action Action) (bool, error) {
	oldPF, newPF := filepath.Base(action.From), filepath.Base(action.To)
	if oldPF == newPF {
		return false, nil
	}
	src := filepath.Join(action.From, oldPF+".ebuild")
	fi, err := os.Lstat(src)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !fi.Mode().IsRegular() {
		return false, fmt.Errorf("moveinst: saved ebuild is not a regular file: %s", src)
	}
	dst := filepath.Join(action.From, newPF+".ebuild")
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		if err == nil {
			return false, fmt.Errorf("moveinst: saved ebuild already exists: %s", dst)
		}
		return false, err
	}
	return true, nil
}

func metadataReasons(action Action) []string {
	var reasons []string
	for _, reason := range action.Reasons {
		if !strings.Contains(reason, " moved to ") {
			reasons = append(reasons, reason)
		}
	}
	for _, key := range dependencyKeys {
		if _, exists := action.Files[key]; exists {
			reasons = append(reasons, fmt.Sprintf("'%s' has outdated metadata", action.CPV))
			break
		}
	}
	return reasons
}

func checkPackage(vdbRoot string, pkg vdb.Package, commands []Command) (Action, bool, error) {
	cp, slot, subslot := pkg.CP(), pkg.Slot, pkg.Subslot
	var reasons []string
	for _, command := range commands {
		switch command.Kind {
		case "move":
			if cp == command.Package {
				cp = command.Destination
				reasons = append(reasons, fmt.Sprintf("'%s' moved to '%s'", pkg.CPV(), cp))
			}
		case "slotmove":
			if slot != command.OldSlot || !slotMoveMatches(command, cp, slot, subslot, pkg) {
				continue
			}
			if subslot == slot || subslot == command.NewSlot {
				subslot = ""
			}
			slot = command.NewSlot
			reasons = append(reasons, fmt.Sprintf("'%s' slot moved from '%s' to '%s'", pkg.CPV(), command.OldSlot, command.NewSlot))
		}
	}
	files := map[string]string{}
	original := map[string]string{
		"BDEPEND": pkg.BDepend, "DEPEND": pkg.Depend, "IDEPEND": pkg.IDepend,
		"PDEPEND": pkg.PDepend, "RDEPEND": pkg.RDepend,
	}
	for _, key := range dependencyKeys {
		updated, err := updateDependency(original[key], commands...)
		if err != nil {
			return Action{}, false, fmt.Errorf("moveinst: update %s for %s: %w", key, pkg.CPV(), err)
		}
		if updated != original[key] {
			files[key] = updated + "\n"
		}
	}
	metadataChanged := len(files) != 0
	if slot != pkg.Slot {
		slotValue := slot
		if subslot != "" {
			slotValue += "/" + subslot
		}
		files["SLOT"] = slotValue + "\n"
	}
	category, packageName, _ := strings.Cut(cp, "/")
	resultCPV := cp + "-" + pkg.Version
	from := filepath.Join(vdbRoot, pkg.Category, pkg.Package+"-"+pkg.Version)
	to := filepath.Join(vdbRoot, category, packageName+"-"+pkg.Version)
	if from != to {
		files["CATEGORY"] = category + "\n"
		files["PF"] = packageName + "-" + pkg.Version + "\n"
	}
	if from == to && len(files) == 0 {
		return Action{}, false, nil
	}
	if len(reasons) == 0 {
		reasons = []string{fmt.Sprintf("'%s' has outdated metadata", pkg.CPV())}
	} else if metadataChanged {
		reasons = append(reasons, fmt.Sprintf("'%s' has outdated metadata", pkg.CPV()))
	}
	return Action{CPV: pkg.CPV(), ResultCPV: resultCPV, From: from, To: to, Files: files, Reasons: reasons}, true, nil
}

// Match against the identity produced by previous lines in this file.
// A version-restricted slotmove applies to an installed package. It cannot
// safely retarget every dependency that mentions the old slot.
func slotMoveMatches(cmd Command, cp, slot, subslot string, pkg vdb.Package) bool {
	spec := cmd.Constraint
	if spec == nil {
		return cmd.Package == cp
	}
	if spec.CP() != cp || spec.Slot != "" && spec.Slot != slot || spec.Subslot != "" && spec.Subslot != atom.EffectiveSubslot(slot, subslot) {
		return false
	}
	if spec.Version != nil {
		v, err := atom.ParseVersion(pkg.Version)
		if err != nil || !spec.MatchesVersion(v) {
			return false
		}
	}
	if len(spec.UseFlags) == 0 {
		return true
	}
	enabled, declared := map[string]bool{}, map[string]bool{}
	for _, flag := range pkg.Use {
		enabled[flag] = true
	}
	for _, list := range [][]string{pkg.IUse, pkg.EffectiveIUse} {
		for _, flag := range list {
			declared[strings.TrimLeft(flag, "+-")] = true
		}
	}
	return atom.UseDependenciesMatch(spec.UseFlags, enabled, declared, nil)
}

// Parse each field once. A repository can have hundreds of updates.
func updateDependency(value string, commands ...Command) (string, error) {
	if len(commands) == 0 || strings.TrimSpace(value) == "" {
		return value, nil
	}
	tree, err := depstring.Parse(value)
	if err != nil {
		return "", err
	}
	if !updateNode(tree, commands) {
		return value, nil
	}
	return tree.String(), nil
}

func updateNode(node depstring.DepNode, commands []Command) bool {
	updateAtom := func(raw string) (string, bool) {
		parsed, err := atom.Parse(raw)
		if err != nil {
			return raw, false
		}
		cp := parsed.CP()
		changed := false
		for _, command := range commands {
			if cp != command.Package {
				continue
			}
			switch command.Kind {
			case "move":
				cp = command.Destination
				parsed.Category, parsed.Package, _ = strings.Cut(cp, "/")
				changed = true
			case "slotmove":
				if parsed.Slot == command.OldSlot {
					if parsed.Subslot == command.OldSlot {
						parsed.Subslot = command.NewSlot
					}
					parsed.Slot = command.NewSlot
					changed = true
				}
			}
		}
		if !changed {
			return raw, false
		}
		return parsed.String(), true
	}
	changed := false
	switch value := node.(type) {
	case *depstring.AtomDep:
		value.Atom, changed = updateAtom(value.Atom)
	case *depstring.Block:
		value.Atom, changed = updateAtom(value.Atom)
	case *depstring.WeakBlock:
		value.Atom, changed = updateAtom(value.Atom)
	case *depstring.AllOfGroup:
		for _, child := range value.Children {
			changed = updateNode(child, commands) || changed
		}
	case *depstring.AnyOfGroup:
		for _, child := range value.Children {
			changed = updateNode(child, commands) || changed
		}
	case *depstring.XorOfGroup:
		for _, child := range value.Children {
			changed = updateNode(child, commands) || changed
		}
	case *depstring.AtMostOneOfGroup:
		for _, child := range value.Children {
			changed = updateNode(child, commands) || changed
		}
	case *depstring.UseConditional:
		for _, child := range value.Children {
			changed = updateNode(child, commands) || changed
		}
	}
	return changed
}

func loadCommands(repositories []Repository) (map[string][]Command, string, error) {
	result := map[string][]Command{}
	master := ""
	for _, repository := range repositories {
		if repository.Master {
			master = repository.Name
		}
		commands, err := portage.ReadRepositoryUpdates(repository.Root)
		if err != nil {
			return nil, "", fmt.Errorf("moveinst: %w", err)
		}
		result[repository.Name] = commands
	}
	return result, master, nil
}

func reasonKind(reason string) string {
	if strings.Contains(reason, "slot moved") {
		return "slotmove"
	}
	if strings.Contains(reason, "moved to") {
		return "move"
	}
	return "metadata"
}

func Apply(actions []Action, config ApplyConfig) (returnErr error) {
	if config.RootDir == "" || config.VDBRoot == "" || config.JournalDir == "" {
		return fmt.Errorf("moveinst: incomplete apply configuration")
	}
	for _, action := range actions {
		if err := validateAction(config.VDBRoot, action); err != nil {
			return err
		}
	}
	var operation *journal.Journal
	var err error
	if filepath.Clean(config.RootDir) == string(filepath.Separator) {
		operation, err = journal.BeginLiveRoot(config.JournalDir)
	} else {
		operation, err = journal.Begin(config.JournalDir, config.RootDir)
	}
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			returnErr = errors.Join(returnErr, operation.Rollback())
		}
	}()
	for _, action := range actions {
		if action.From != action.To {
			if err := operation.CaptureTree(action.From); err != nil {
				return err
			}
			if err := operation.CaptureAbsentTree(action.To); err != nil {
				return err
			}
			continue
		}
		var paths []string
		for name := range action.Files {
			paths = append(paths, filepath.Join(action.From, name))
		}
		sort.Strings(paths)
		if err := operation.CaptureBatch(paths); err != nil {
			return err
		}
	}
	for _, action := range actions {
		target := action.From
		if action.From != action.To {
			if err := os.MkdirAll(filepath.Dir(action.To), 0o755); err != nil {
				return err
			}
			if err := unix.Renameat2(unix.AT_FDCWD, action.From, unix.AT_FDCWD, action.To, unix.RENAME_NOREPLACE); err != nil {
				return err
			}
			target = action.To
			if action.RenameEbuild {
				src := filepath.Join(target, filepath.Base(action.From)+".ebuild")
				dst := filepath.Join(target, filepath.Base(action.To)+".ebuild")
				if err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE); err != nil {
					return fmt.Errorf("moveinst: rename saved ebuild %s: %w", src, err)
				}
			}
		}
		names := make([]string, 0, len(action.Files))
		for name := range action.Files {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			value := action.Files[name]
			if err := writeMetadata(filepath.Join(target, name), []byte(value)); err != nil {
				return err
			}
		}
	}
	if err := operation.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

func validateAction(vdbRoot string, action Action) error {
	validPackagePath := func(path string) bool {
		relative, err := filepath.Rel(vdbRoot, path)
		if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return false
		}
		parts := strings.Split(filepath.ToSlash(relative), "/")
		return len(parts) == 2 && parts[0] != "" && parts[1] != "" && parts[0] != "." && parts[1] != "."
	}
	if !validPackagePath(action.From) || !validPackagePath(action.To) {
		return fmt.Errorf("moveinst: action %s has path outside direct VDB package entries", action.CPV)
	}
	level, err := vdb.ReadEAPI(action.From)
	if err != nil {
		return err
	}
	if !eapis.Lookup(level).Known {
		return fmt.Errorf("moveinst: %s has unsupported EAPI %q", action.CPV, level)
	}
	rename, err := savedRecipeRename(action)
	if err != nil {
		return err
	}
	if rename != action.RenameEbuild {
		return fmt.Errorf("moveinst: saved ebuild changed for %s", action.CPV)
	}
	allowed := map[string]bool{
		"BDEPEND": true, "DEPEND": true, "IDEPEND": true, "PDEPEND": true, "RDEPEND": true,
		"SLOT": true, "CATEGORY": true, "PF": true, "REQUIRED_USE": true, "IUSE": true,
	}
	for name := range action.Files {
		if !allowed[name] {
			return fmt.Errorf("moveinst: action %s has unsafe metadata name %q", action.CPV, name)
		}
	}
	return nil
}

func writeAtomic(path string, data []byte) error {
	mode := os.FileMode(0o644)
	uid, gid := -1, -1
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			uid, gid = int(stat.Uid), int(stat.Gid)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary)
	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		return err
	}
	if uid >= 0 {
		if err := file.Chown(uid, gid); err != nil {
			_ = file.Close()
			return err
		}
	}
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	err = directory.Sync()
	if closeErr := directory.Close(); err == nil {
		err = closeErr
	}
	return err
}
