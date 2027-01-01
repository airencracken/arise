// Package resolve provides the core dependency resolverfor the arise project
// manager. It implements a backtracking dependency resolution algorithm
// equivalent to emerge's --backtrack functionality.
package resolve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/buildusage"
	"github.com/airencracken/arise/internal/depstring"
	eapis "github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/portage"
)

// ResolveConfig holds configuration parameters for the dependency resolver.
type ResolveConfig struct {
	// AllowWorldHolds enables a partial update only for callers that can
	// present deferrals. Rescue and analysis must solve the original request.
	AllowWorldHolds             bool
	inspectWorldCycles          bool
	PythonRepair                string // digest of the Python repair checkpoint owning a package cohort
	Strictness                  Strictness
	Backtrack                   int      // max backtrack levels (default 10)
	Deep                        bool     // -D, consider full dependency tree
	CompleteGraph               bool     // rebuild reverse deps when packages change
	RebuildConsumers            bool     // rebuild := consumers of providers changed by this plan, as Portage does
	NewUse                      bool     // -N, rebuild when USE flags changed
	Update                      bool     // -u, update packages
	Oneshot                     bool     // -1, install without adding to world
	NoDeps                      bool     // skip dependency resolution
	OnlyDeps                    bool     // only install dependencies, not target
	OnlyDepsWithRdeps           string   // --onlydeps-with-rdeps (y/n, empty is default)
	OnlyDepsWithIDeps           string   // --onlydeps-with-ideps (y/n, empty is default)
	RootDeps                    string   // --root-deps=True|rdeps
	EmptyTree                   bool     // -e, rebuild entire tree as if empty
	Reinstall                   bool     // force reinstall of already-installed packages
	ExplicitReinstall           bool     // reinstall same-version package atoms named directly by the user
	ChangedUse                  bool     // reinstall when USE flags changed
	ChangedDeps                 bool     // reinstall when DEPENDs changed
	DynamicDeps                 bool     // use current ebuild deps for installed packages when available
	KeepGoing                   bool     // continue on errors
	Exclude                     []string // packages to exclude
	FetchOnly                   bool     // only fetch sources
	BuildPkgOnly                bool     // build binary packages without installing
	Pretend                     bool     // -p, dry run
	Ask                         bool     // -a, prompt before proceeding
	Quiet                       bool     // -q, minimal output
	Verbose                     bool     // -v, verbose output
	Tree                        bool     // -t, display dependency tree
	Resume                      bool     // resume last operation
	SkipFirst                   bool     // skip first package in resume
	AutoUnmaskWrite             bool     // --autounmask-write, write package.unmask entries
	UnsortedDisplay             bool     // --unordered-display, don't sort results
	Jobs                        int      // -j, parallel jobs
	SmartJobs                   bool
	JobsMemoryMiB, JobsCPUs     int64
	CompilerJobs                int
	Resources                   *buildusage.Plan
	ReadyRank                   []int   // Execution only, set after resolution.
	LoadAverage                 float64 // --load-average
	IgnoreBuiltSlotOperatorDeps string  // --ignore-built-slot-operator-deps
	WithBdeps                   string  // --with-bdeps (y/n)
	WithBdepsAuto               bool    // --with-bdeps-auto
	BinpkgRespectUse            bool    // --binpkg-respect-use
	UsePkg                      bool    // -k, use binary packages
	EPrefix                     string
	UsePkgOnly                  bool     // -K, only use binary packages
	BuildPkg                    bool     // -b, build binary packages
	NoReplace                   bool     // --noreplace, skip if already installed
	BinpkgDir                   string   // directory for binary packages
	BinhostURLs                 []string // remote binhost URLs
	GetBinPkg                   bool     // --getbinpkg
	GetBinPkgOnly               bool     // --getbinpkgonly
	PortageConfig               *portage.Config
	WorldSet                    *WorldSet
	SystemSet                   *WorldSet
	PackageSetExpander          func(string) ([]string, error)

	// RemoteBinpkgs holds advertised candidates; acquisition follows planning.
	RemoteBinpkgs []*binpkg.BinPkgInfo
	// BinaryInventory confines a source-free plan to an already checked snapshot.
	BinaryInventory   map[string][]*binpkg.BinPkgInfo
	SignedBinaryHooks bool
	localBinaries     func(string) ([]*binpkg.BinPkgInfo, error)
	// WorldSelections is the command's proposed world bookkeeping, bound to approval.
	WorldSelections []string
	// InstalledByDomain supplies immutable installed-state views for cross-root
	// verification. Missing domains retain the historical single-graph view.
	// Planned actions are overlaid from the transaction graph in every domain;
	// action placement becomes explicit when the cross-root scheduler lands.
	InstalledByDomain map[DependencyDomain]*DepGraph
	replacementGraph  *DepGraph
	BuildRootsSHA256  string
	// exactBacktrackBudget is set by ResolveContext for replay attempts. It
	// distinguishes an exhausted zero budget from the public zero value, which
	// retains the historical default of ten backtracks.
	exactBacktrackBudget bool
	heldSlots            map[worldSlot]bool
}

func (c *ResolveConfig) Defaults() {
	if c.Backtrack <= 0 {
		c.Backtrack = 10
	}
}

// ResolveResult holds the result of a dependency resolution.
type ResolveResult struct {
	ReplacementCycle   bool // A phase failure involves a departing provider in the same cycle.
	DeferredUpdates    *WorldDeferral
	Install            []PkgAction // packages to install/update
	Uninstall          []PkgAction // packages to remove (blocks)
	Conflicts          []string    // list of unresolvable conflicts
	Warnings           []string    // non-fatal state requiring user attention
	WarningDiagnostics []WarningDiagnostic
	BacktrackLevel     int // how many backtrack levels were used
	DecisionHistory    []BacktrackDecision
	BranchEvaluations  []BranchEvaluation
	Metrics            ResolveMetrics
	ConflictDetails    []ConflictDetail
	DecisionLedger     DecisionLedger
	Verified           bool             // final installed-state overlay passed whole-state verification
	Verification       string           // verified, failed, skipped-nodeps, or incomplete
	Incomplete         *IncompleteCause `json:"incomplete,omitempty"`
	retryChoices       []replayDecision
	worldHolds         map[worldSlot]bool
	cycleConsumers     []string
}

// WarningDiagnostic attaches a stable source span to a human warning. Columns
// are zero-based byte offsets into Source; dependency atoms are ASCII.
type WarningDiagnostic struct {
	Summary    string `json:"summary"`
	Message    string `json:"message"`
	Source     string `json:"source"`
	Start      int    `json:"start"`
	End        int    `json:"end"`
	Annotation string `json:"annotation"`
	Blocker    string `json:"blocker,omitempty"`
	BlockerCPV string `json:"blocker_cpv,omitempty"`
}

const (
	MaxDecisionRecords = 4096
	MaxDecisionBytes   = 1 << 20
)

type DecisionLedger struct {
	Records        []CandidateDecision `json:"records"`
	Truncated      bool                `json:"truncated"`
	OmittedRecords int                 `json:"omitted_records"`
	EncodedBytes   int                 `json:"encoded_bytes"`
}

type CandidateDecision struct {
	ID           string   `json:"id"`
	Outcome      string   `json:"outcome"`
	State        string   `json:"state"`
	CPV          string   `json:"cpv"`
	Slot         string   `json:"slot"`
	Subslot      string   `json:"subslot,omitempty"`
	Repository   string   `json:"repository,omitempty"`
	ActionID     string   `json:"action_id,omitempty"`
	Reasons      []string `json:"reasons"`
	Requirements []string `json:"requirements,omitempty"`
}

// IncompleteCause explains why resolution stopped before it could produce an
// executable, whole-state-verified plan.
type IncompleteCause struct {
	Kind           string        `json:"kind"`
	Phase          string        `json:"phase"`
	Elapsed        time.Duration `json:"elapsed"`
	DecisionsUsed  int           `json:"decisions_used"`
	BacktracksUsed int           `json:"backtracks_used"`
	Message        string        `json:"message"`
}

// BacktrackDecision records one rejected preference and the deterministic
// alternative selected for exploration. Entries commit and roll back with
// speculative resolver transactions, keeping the ledger equal to budget used.
type BacktrackDecision struct {
	Kind string `json:"kind"`
	Key  string `json:"key"`
	From string `json:"from"`
	To   string `json:"to"`
}

// BranchEvaluation is a deterministic trace row for one concurrently explored
// replay alternative. These rows are suitable for tables, timelines and graph
// visualizations without parsing human diagnostics.
type BranchEvaluation struct {
	DecisionKey   string   `json:"decision_key"`
	Option        string   `json:"option"`
	Outcome       string   `json:"outcome"`
	BacktrackUsed int      `json:"backtrack_used"`
	Conflicts     []string `json:"conflicts,omitempty"`
}

const (
	VerificationVerified      = "verified"
	VerificationFailed        = "failed"
	VerificationSkippedNoDeps = "skipped-nodeps"
	VerificationIncomplete    = "incomplete"
)

type ConflictDetail struct {
	Kind         string                `json:"kind"`
	Package      string                `json:"package"`
	Slot         string                `json:"slot,omitempty"`
	Message      string                `json:"message"`
	Requirements []ConflictRequirement `json:"requirements,omitempty"`
	Candidates   []ConflictCandidate   `json:"candidates,omitempty"`
	Alternatives []ConflictAlternative `json:"alternatives,omitempty"`
}

// ConflictAlternative is a policy change which may resolve a conflict. The
// resolver records provenance-backed candidates; callers must re-resolve and
// independently validate them before setting Validated.
type ConflictAlternative struct {
	RequiresApproval bool     `json:"requires_approval,omitempty"`
	RemovedPackages  []string `json:"removed_packages,omitempty"`
	PreExisting      int      `json:"pre_existing_violations,omitempty"`
	Downgrades       []string `json:"downgrades,omitempty"`
	PreviewOptions   []string `json:"preview_options,omitempty"`
	PackageUse       []string `json:"package_use,omitempty"`
	ActionCount      int      `json:"action_count,omitempty"`
	Kind             string   `json:"kind"`
	Package          string   `json:"package"`
	UseChanges       []string `json:"use_changes,omitempty"`
	Requester        string   `json:"requester,omitempty"`
	Validated        bool     `json:"validated"`
	Command          string   `json:"command,omitempty"`
	Summary          string   `json:"summary,omitempty"`
}

type ConflictRequirement struct {
	Atom   string `json:"atom"`
	Reason string `json:"reason,omitempty"`
}

type ConflictCandidate struct {
	CPV        string   `json:"cpv"`
	State      string   `json:"state"` // installed or available
	Repository string   `json:"repository,omitempty"`
	Visible    bool     `json:"visible"`
	Visibility string   `json:"visibility,omitempty"`
	Satisfies  []string `json:"satisfies,omitempty"`
	Rejects    []string `json:"rejects,omitempty"`
}

func cloneConflictDetails(src []ConflictDetail) []ConflictDetail {
	dst := append([]ConflictDetail(nil), src...)
	for i := range dst {
		dst[i].Requirements = append([]ConflictRequirement(nil), src[i].Requirements...)
		dst[i].Candidates = append([]ConflictCandidate(nil), src[i].Candidates...)
		dst[i].Alternatives = append([]ConflictAlternative(nil), src[i].Alternatives...)
		for j := range dst[i].Alternatives {
			dst[i].Alternatives[j].PreviewOptions = slices.Clone(src[i].Alternatives[j].PreviewOptions)
			dst[i].Alternatives[j].PackageUse = slices.Clone(src[i].Alternatives[j].PackageUse)
			dst[i].Alternatives[j].UseChanges = append([]string(nil), src[i].Alternatives[j].UseChanges...)
		}
	}
	return dst
}

type ResolveMetrics struct {
	Search, DirectUpdateRefresh, CompleteGraph, Verification, Sort time.Duration
	CompleteGraphPasses, CandidateEvaluations                      uint64
	ReplayBranches, VerifierPasses, VerifierRepairs                uint64
	UndoLogOperations, CancellationChecks                          uint64
	Allocations, AllocatedBytes                                    uint64
	CandidateCacheHits, CandidateCacheMisses                       uint64
}

// PkgAction describes a single package action (install, update, uninstall, etc.)
type PkgAction struct {
	Atom                 *atom.Atom // the package
	Action               string     // "install", "update", "reinstall", "uninstall"
	Reason               string     // why (e.g. "dependency of @world", "blocked by ...")
	Slot                 string     // the slot of the package to install
	Subslot              string     // the subslot
	Repository           string     // selected repository
	RepositoryPath       string
	SrcURI               string
	EAPI                 string `json:",omitempty"`
	Properties           string `json:",omitempty"`
	Restrict             string
	IUse                 string // resolver-selected repository IUSE domain for VDB serialization
	UseFlags             map[string]bool
	InstalledPhaseEnvABI string `json:",omitempty"`
	// NewSlot distinguishes a parallel install from the first install of
	// this package in the action's root. It does not replace an occupant.
	NewSlot bool `json:"-"`
	// ConfiguredUseFlags preserves policy before hypothetical USE changes
	// on a blocked plan. UseFlags still describes the resolver's candidate.
	ConfiguredUseFlags map[string]bool `json:"-"`
	// AlsoReplacesSlot names the old slot at this exact CPV when a
	// distinct version already occupies the destination slot (PMS 11.1.2).
	AlsoReplacesSlot     string
	InstalledVersion     string
	InstalledSlot        string
	InstalledSubslot     string
	InstalledRepository  string
	InstalledUseFlags    map[string]bool
	InstalledIUseFlags   map[string]bool
	UseExpand            []string
	UseExpandHidden      []string
	UseExpandImplicit    []string
	ForcedUseFlags       map[string]bool
	MaskedUseFlags       map[string]bool
	MergeType            string // source or binary
	BinaryPath           string
	SourceMetadataSHA256 string                      `json:",omitempty"`
	BinaryMetadataSHA256 string                      `json:",omitempty"`
	BinaryRuntime        *binpkg.RuntimeDependencies `json:",omitempty"`
	RemoteBinary         bool                        `json:",omitempty"`
	Unsorted             bool                        // if true, exclude from topological sort
	Domain               DependencyDomain            // filesystem domain receiving/removing this package
	// Prerequisites are exact planned-action identities that must commit before
	// this action may run. Edges within an unavoidable dependency cycle are
	// omitted so a scheduler can treat the SCC as an ordered serial component.
	Prerequisites  []string
	RebuildAfterCP string // provider update that must commit before this rebuild
	// RemovalBefore lists blocker requesters and any provider whose
	// replacement would break the installed package’s removal hooks.
	RemovalBefore []string
	// BeforeBuildRemovals identifies exact unmerges required before source phases.
	BeforeBuildRemovals []string `json:",omitempty"`
}

// ActionIdentity is stable across process boundaries and distinguishes slots,
// repositories and dependency domains as well as CPV.
func ActionIdentity(action PkgAction) string {
	atomText := "<nil>"
	if action.Atom != nil {
		atomText = action.Atom.String()
	}
	domain := normalizedActionDomain(action.Domain)
	return strings.Join([]string{string(domain), atomText, action.Slot, action.Subslot, action.Repository}, "|")
}

// PkgNode represents a package in the dependency graph.
type PkgNode struct {
	Atom      *atom.Atom
	Installed bool
	Versions  map[string]*VersionInfo   // version string -> version info
	Slots     map[string][]*VersionInfo // slot -> versions in that slot
	Deps      []*DepEdge                // dependency edges
	RevDeps   []*DepEdge                // reverse dependency edges
}

// VersionInfo holds per-version data for a package.
type VersionInfo struct {
	Package                 *PkgNode
	Version                 *atom.Version
	Slot                    string
	Subslot                 string
	UseFlags                map[string]bool
	IUse                    string
	InstalledUseFlags       map[string]bool
	InstalledIUseFlags      map[string]bool
	InstalledEffectiveIUse  []string // nil for legacy records without IUSE_EFFECTIVE
	Installed               bool
	Available               bool   // version exists in a configured repository
	DepStr                  string // raw dependency string (combined)
	Depend                  string // DEPEND value
	Rdepend                 string // RDEPEND value
	Bdepend                 string // BDEPEND value
	Idepend                 string // IDEPEND value
	Pdepend                 string // PDEPEND value
	InstalledDepend         string
	InstalledRdepend        string
	InstalledBdepend        string
	InstalledIdepend        string
	InstalledPdepend        string
	InstalledRequiredUse    string
	DependencyMetadataKnown bool // empty dependency strings are authoritative, not a package-edge fallback
	InstalledDepsKnown      bool // VDB supplied all five fields, including an empty set
	InstalledEAPI           string
	InstalledNoRemovalHooks bool
	InstalledPhaseEnvABI    string
	Keywords                string // ebuild keywords (e.g. "amd64 ~x86")
	RequiredUse             string // REQUIRED_USE constraint
	License                 string // LICENSE value
	Properties              string
	Repository              string // repository selected for this version
	RepositoryPriority      int
	RepositoryPath          string
	EAPIDeprecated          bool
	SrcURI                  string
	Homepage                string
	Restrict                string
	EAPI                    string
}

// DepEdge represents a dependency relationship between packages.
type DepEdge struct {
	owner       *VersionInfo // selected parent for PMS 8.3.2 weak self-blocks
	From        *PkgNode
	To          *PkgNode
	Type        DepType
	Domain      DependencyDomain // filesystem root in which this dependency is satisfied
	EAPI        string           // selected parent EAPI governing dependency semantics
	DepAtom     *atom.Atom       // the atom as specified in the dep string
	UseCond     string           // USE flag condition (empty = always)
	Block       bool             // is this a blocker?
	StrongBlock bool             // !!atom: blocked package must be removed before merge
	AnyOf       []*DepAtom       // if non-nil, this is an any-of group
	AnyOfGroups [][]*DepAtom     // conjunction members for each alternative
	UseFlags    map[string]bool  // effective USE state of the selected parent version
}

// DependencyDomain identifies the Portage root associated with a dependency
// class. Keeping this on graph edges prevents native build/install tools from
// being conflated with target or runtime dependencies as cross-root support is
// expanded.
type DependencyDomain string

const (
	DomainBROOT   DependencyDomain = "BROOT"
	DomainSYSROOT DependencyDomain = "SYSROOT"
	// EAPI 7 always appends EPREFIX to SYSROOT (PMS table 8.3).
	DomainSYSROOT7 DependencyDomain = "SYSROOT7"
	DomainROOT     DependencyDomain = "ROOT"
)

// DepType classifies a dependency.
type DepType int

const (
	_              DepType = iota
	DepTypeBuild           // BDEPEND
	DepTypeRuntime         // RDEPEND
	DepTypeDepend          // DEPEND
	DepTypePost            // PDEPEND
	DepTypeInstall         // IDEPEND
)

func (d DepType) fieldName() string {
	switch d {
	case DepTypeDepend:
		return "DEPEND"
	case DepTypeBuild:
		return "BDEPEND"
	case DepTypeInstall:
		return "IDEPEND"
	case DepTypeRuntime:
		return "RDEPEND"
	case DepTypePost:
		return "PDEPEND"
	default:
		return "dependency"
	}
}

func dependencyDomain(depType DepType) DependencyDomain {
	switch depType {
	case DepTypeBuild, DepTypeInstall:
		return DomainBROOT
	case DepTypeDepend:
		return DomainSYSROOT
	default:
		return DomainROOT
	}
}

func dependencyDomainForEAPI(depType DepType, rawEAPI string) DependencyDomain {
	if depType != DepTypeDepend {
		return dependencyDomain(depType)
	}
	if f := eapis.Lookup(rawEAPI); f.Known && !f.BDepend {
		// Before EAPI 7 there is no BDEPEND/SYSROOT split. DEPEND is
		// satisfied in Portage's running build root (our BROOT domain).
		return DomainBROOT
	}
	return DomainSYSROOT
}

// DepAtom holds a dependency atom and metadata.
type DepAtom struct {
	Atom              *atom.Atom
	UseCond           string
	Block             bool
	StrongBlock       bool
	AnyOf             []*DepAtom
	choices           [][]*DepAtom
	conditionalOption bool // first member of an immediate USE-conditional alternative
	allOfOption       bool // first member of an explicit conjunction in an any-of
}

// WorldSet represents the set of explicitly requested packages.
type WorldSet struct {
	Entries []string
	// Defer read errors until set expansion or an automatic blocker
	// departure needs the selection. Unrelated rescue plans can proceed.
	LoadError error
}

// DepGraph is the dependency graph used by the resolver.
type DepGraph struct {
	Packages    map[string]*PkgNode // CP -> node
	Providers   map[string]string   // provider CP -> virtual CP (which virtual this package provides)
	ProvidersOf map[string][]string // virtual CP -> provider CPs that satisfy the virtual
}

// NewDepGraph creates a new empty dependency graph.
func NewDepGraph() *DepGraph {
	return &DepGraph{
		Packages:    make(map[string]*PkgNode),
		Providers:   make(map[string]string),
		ProvidersOf: make(map[string][]string),
	}
}

// AddPackage adds a package node to the graph.
func (g *DepGraph) AddPackage(cp string) *PkgNode {
	if n, ok := g.Packages[cp]; ok {
		return n
	}
	n := &PkgNode{
		Atom:     mustParseAtom(cp),
		Versions: make(map[string]*VersionInfo),
		Slots:    make(map[string][]*VersionInfo),
	}
	g.Packages[cp] = n
	return n
}

// AddProvider records that providerCP provides virtualCP.
func (g *DepGraph) AddProvider(virtualCP, providerCP string) {
	g.Providers[providerCP] = virtualCP
	g.ProvidersOf[virtualCP] = append(g.ProvidersOf[virtualCP], providerCP)
}

// AddVersion adds a version to an existing package in the graph.
// If a version with the same key already exists, it merges metadata
// (e.g. installed flag and DEPEND strings) rather than overwriting.
func (g *DepGraph) AddVersion(cp, version, slot, subslot string, installed bool, useFlags map[string]bool, keywords string) *VersionInfo {
	return g.AddVersionFromRepository(cp, version, slot, subslot, installed, useFlags, keywords, "")
}

// AddVersionFromRepository retains repository identity for repo-qualified
// package policy and later visibility decisions.
func (g *DepGraph) AddVersionFromRepository(cp, version, slot, subslot string, installed bool, useFlags map[string]bool, keywords, repository string) *VersionInfo {
	if mainSlot, encodedSubslot, combined := strings.Cut(slot, "/"); combined {
		slot = mainSlot
		if subslot == "" {
			subslot = encodedSubslot
		}
	}
	n := g.AddPackage(cp)
	key := versionRepositoryKey(version, repository)
	// A repository can change SLOT without changing the CPV. Keep the
	// recipe at the ordinary key and the old installed instance separate.
	if existing := n.Versions[key]; existing != nil && existing.Slot != slot && existing.Installed != installed {
		// A version cannot start with NUL. A suffix could collide with
		// a real repository name when the VDB omitted its repository.
		installedKey := "\x00" + key
		if installed {
			key = installedKey
		} else {
			n.Versions[installedKey] = existing
			delete(n.Versions, key)
		}
	}
	if existing, ok := n.Versions[key]; ok {
		if !installed {
			existing.Available = true
		}
		if installed {
			existing.Installed = true
			existing.InstalledUseFlags = useFlags
			if repository != "" {
				existing.Repository = repository
			}
			n.Installed = true
			if existing.Version != nil {
				n.Atom.Version = existing.Version
				n.Atom.Slot = slot
				n.Atom.Subslot = subslot
			}
		}
		return existing
	}
	ver, _ := atom.ParseVersion(version)
	vi := &VersionInfo{
		Package:    n,
		Version:    ver,
		Slot:       slot,
		Subslot:    subslot,
		UseFlags:   useFlags,
		Installed:  installed,
		Available:  !installed,
		Keywords:   keywords,
		Repository: repository,
	}
	if installed {
		vi.InstalledUseFlags = useFlags
	}
	n.Versions[key] = vi
	n.Slots[slot] = append(n.Slots[slot], vi)
	if installed {
		n.Installed = true
		if n.Atom != nil && ver != nil {
			n.Atom.Version = ver
			n.Atom.Slot = slot
			n.Atom.Subslot = subslot
		}
	}
	return vi
}

func versionRepositoryKey(version, repository string) string {
	if repository == "" {
		return version
	}
	return version + "\x00" + repository
}

func versionActionKey(cp string, version *VersionInfo) string {
	if version == nil || version.Version == nil {
		return cp
	}
	return cp + "-" + versionRepositoryKey(version.Version.Raw, version.Repository)
}

func domainActionKey(key string, domain DependencyDomain) string {
	if domain == "" || domain == DomainROOT {
		return key
	}
	return string(domain) + "\x00" + key
}

func normalizedActionDomain(domain DependencyDomain) DependencyDomain {
	if domain == "" {
		return DomainROOT
	}
	return domain
}

func actionVersionKey(action *PkgAction) string {
	if action == nil || action.Atom == nil || action.Atom.Version == nil {
		return ""
	}
	return domainActionKey(action.Atom.CP()+"-"+versionRepositoryKey(action.Atom.Version.Raw, action.Repository), action.Domain)
}

// AddDep adds a dependency edge between packages.
func (g *DepGraph) AddDep(fromCP, toCP, depAtomStr string, depType DepType, useCond string, block bool) {
	to := g.AddPackage(toCP)
	depAtom, err := atom.Parse(depAtomStr)
	if err != nil {
		// best-effort parse
		depAtom = &atom.Atom{Category: to.Atom.Category, Package: to.Atom.Package}
	}
	g.AddParsedDep(fromCP, toCP, depAtom, depType, useCond, block)
}

// AddParsedDep adds an edge from an atom already parsed by the immutable graph
// construction stage. The top-level value is copied so callers and individual
// edges retain independent mutable fields; parsed Version data is immutable.
func (g *DepGraph) AddParsedDep(fromCP, toCP string, parsed *atom.Atom, depType DepType, useCond string, block bool) {
	from := g.AddPackage(fromCP)
	to := g.AddPackage(toCP)
	depAtom := parsed
	if parsed == nil {
		depAtom = &atom.Atom{Category: to.Atom.Category, Package: to.Atom.Package}
	} else {
		copied := *parsed
		depAtom = &copied
	}
	edge := &DepEdge{
		From:    from,
		To:      to,
		Type:    depType,
		Domain:  dependencyDomain(depType),
		DepAtom: depAtom,
		UseCond: useCond,
		Block:   block,
	}
	from.Deps = append(from.Deps, edge)
	to.RevDeps = append(to.RevDeps, edge)
}

// AddAnyOfDep adds an any-of (||) dependency edge.
func (g *DepGraph) AddAnyOfDep(fromCP string, depType DepType, options []*DepAtom) {
	from := g.AddPackage(fromCP)
	edge := &DepEdge{
		From:   from,
		Type:   depType,
		Domain: dependencyDomain(depType),
		AnyOf:  options,
	}
	from.Deps = append(from.Deps, edge)
	for _, opt := range options {
		if !opt.Block && opt.Atom != nil {
			to := g.AddPackage(opt.Atom.CP())
			to.RevDeps = append(to.RevDeps, edge)
		}
	}
}

// GetInstalledVersion returns the installed version info for a package, if any.
func (n *PkgNode) GetInstalledVersion() *VersionInfo {
	var best *VersionInfo
	for _, vi := range n.Versions {
		if vi != nil && vi.Installed {
			if best == nil || (vi.Version != nil && (best.Version == nil || vi.Version.Compare(best.Version) > 0)) {
				best = vi
			}
		}
	}
	return best
}

// GetInstalledVersionForSlot returns the installed instance replaced by a
// selected candidate. Package-wide lookup is wrong for slotted packages: a new
// kernel/Python/compiler slot must not be classified against an unrelated,
// numerically newer installed slot.
func (n *PkgNode) GetInstalledVersionForSlot(slot string) *VersionInfo {
	var best *VersionInfo
	for _, vi := range n.Versions {
		if vi == nil || !vi.Installed || vi.Slot != slot {
			continue
		}
		if best == nil || (vi.Version != nil && (best.Version == nil || vi.Version.Compare(best.Version) > 0)) {
			best = vi
		}
	}
	return best
}

func matchingInstalledVersion(node *PkgNode, constraint *atom.Atom) *VersionInfo {
	return bestInstalledMatch(node, constraint, nil)
}

func bestInstalledMatch(node *PkgNode, constraint *atom.Atom, keep func(*VersionInfo) bool) *VersionInfo {
	if node == nil {
		return nil
	}
	var best *VersionInfo
	for _, vi := range node.Versions {
		if vi == nil || !vi.Installed || vi.InstalledEAPI != "" && !eapis.Lookup(vi.InstalledEAPI).Known || !versionAtomMatches(node.Atom, constraint, vi, installedFlags(vi)) {
			continue
		}
		if keep != nil && !keep(vi) {
			continue
		}
		if best == nil || (vi.Version != nil && (best.Version == nil || vi.Version.Compare(best.Version) > 0)) {
			best = vi
		}
	}
	return best
}

// An installed dependency in a separate root may have no ebuild or
// package record on the target. Keep recipes separate from installed state.
func (r *resolver) dependencyNode(cp string, domain DependencyDomain) *PkgNode {
	if node := r.graph.Packages[cp]; node != nil {
		return node
	}
	if installed := r.config.InstalledByDomain[domain]; installed != nil {
		return installed.Packages[cp]
	}
	return nil
}

func (r *resolver) installedNode(cp string, domain DependencyDomain) *PkgNode {
	graph := r.graph
	if configured := r.config.InstalledByDomain[normalizedActionDomain(domain)]; configured != nil {
		graph = configured
	}
	return graph.Packages[cp]
}

// occupantNode returns the packages really present before the transaction. An
// empty-tree solve hides them from candidate selection, but they still run
// builds and still leave the slot when their replacement merges.
func (r *resolver) occupantNode(cp string, domain DependencyDomain) *PkgNode {
	if r.config.replacementGraph != nil && r.config.InstalledByDomain[normalizedActionDomain(domain)] == nil {
		return r.config.replacementGraph.Packages[cp]
	}
	return r.installedNode(cp, domain)
}

func (r *resolver) matchingInstalledVersionInDomain(node *PkgNode, constraint *atom.Atom, domain DependencyDomain) *VersionInfo {
	if node == nil || node.Atom == nil {
		return nil
	}
	return matchingInstalledVersion(r.installedNode(node.Atom.CP(), domain), constraint)
}

// PMS 9.2. A version change in either direction retires the installed
// package. The executor only schedules removal hooks for replacements.
func mergeAction(version *atom.Version, installed *VersionInfo) string {
	if installed == nil || installed.Version == nil || version == nil {
		return "install"
	}
	if version.Compare(installed.Version) == 0 {
		return "reinstall"
	}
	return "update"
}

func (r *resolver) effectiveDomain(domain DependencyDomain) DependencyDomain {
	domain = normalizedActionDomain(domain)
	if domain != DomainROOT && r.config.InstalledByDomain[domain] == nil {
		return DomainROOT
	}
	return domain
}

// GetBestVersion returns the highest available version for a package.
func (n *PkgNode) GetBestVersion() *VersionInfo {
	var best *VersionInfo
	for _, vi := range n.Versions {
		if vi == nil || !vi.Available {
			continue
		}
		if betterVersionCandidate(vi, best) {
			best = vi
		}
	}
	return best
}

// GetVersion returns the version matching the given string.
func (n *PkgNode) GetVersion(vStr string) *VersionInfo {
	var best *VersionInfo
	for _, vi := range n.Versions {
		if vi == nil || vi.Version == nil || vi.Version.Raw != vStr {
			continue
		}
		if betterRepositoryCandidate(vi, best) {
			best = vi
		}
	}
	return best
}

func (n *PkgNode) GetVersionFromRepository(vStr, repository string) *VersionInfo {
	return n.Versions[versionRepositoryKey(vStr, repository)]
}

func betterRepositoryCandidate(candidate, current *VersionInfo) bool {
	if candidate == nil {
		return false
	}
	if current == nil {
		return true
	}
	if candidate.RepositoryPriority != current.RepositoryPriority {
		return candidate.RepositoryPriority > current.RepositoryPriority
	}
	return candidate.Repository < current.Repository
}

func betterVersionCandidate(candidate, current *VersionInfo) bool {
	if candidate == nil {
		return false
	}
	if current == nil || current.Version == nil {
		return true
	}
	if candidate.Version == nil {
		return false
	}
	if comparison := candidate.Version.Compare(current.Version); comparison != 0 {
		return comparison > 0
	}
	return betterRepositoryCandidate(candidate, current)
}

// FindMatchingVersion finds a version that satisfies the given constraint atom.
func (n *PkgNode) FindMatchingVersion(constraint *atom.Atom) *VersionInfo {
	// find best version that matches
	var best *VersionInfo
	for _, vi := range n.Versions {
		if vi == nil {
			continue
		}
		if !versionAtomMatches(n.Atom, constraint, vi, vi.UseFlags) {
			continue
		}
		if betterVersionCandidate(vi, best) {
			best = vi
		}
	}
	return best
}

// DefaultResolveConfig returns a ResolveConfig with sensible defaults.
func DefaultResolveConfig() ResolveConfig {
	return ResolveConfig{
		Backtrack:     10,
		Deep:          true,
		Update:        false,
		Jobs:          1,
		KeepGoing:     false,
		WithBdeps:     "auto",
		WithBdepsAuto: true,
		DynamicDeps:   true,
	}
}

// Resolve performs dependency resolution on the given graph for the specified
// targets. It implements the full backtracking algorithm equivalent to
// emerge's --backtrack functionality.
func Resolve(g *DepGraph, targets []string, config ResolveConfig) (*ResolveResult, error) {
	return ResolveContext(context.Background(), g, targets, config)
}

// An empty-tree solve can be retried, cancelled or followed by a regular
// solve on the same graph. Keep installation state private to this request.
// Metadata and parsed atoms are immutable and can be shared.
func (g *DepGraph) emptyTree() *DepGraph {
	view := *g
	view.Packages = make(map[string]*PkgNode, len(g.Packages))
	for cp, n := range g.Packages {
		node := &PkgNode{Atom: n.Atom, Versions: make(map[string]*VersionInfo, len(n.Versions)), Slots: make(map[string][]*VersionInfo, len(n.Slots))}
		view.Packages[cp] = node
		for key, v := range n.Versions {
			version := *v
			version.Package, version.Installed = node, false
			node.Versions[key] = &version
			node.Slots[v.Slot] = append(node.Slots[v.Slot], &version)
		}
	}
	for cp, n := range g.Packages {
		node := view.Packages[cp]
		for _, e := range n.Deps {
			edge := *e
			edge.From = node
			if e.To != nil {
				edge.To = view.Packages[e.To.Atom.CP()]
				if edge.To != nil {
					edge.To.RevDeps = append(edge.To.RevDeps, &edge)
				}
			}
			node.Deps = append(node.Deps, &edge)
		}
	}
	return &view
}

// ResolveContext performs dependency resolution and cooperatively stops when
// ctx is cancelled. Cancellation returns an incomplete result, not a partial
// executable plan.
func ResolveContext(ctx context.Context, g *DepGraph, targets []string, config ResolveConfig) (*ResolveResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	started := time.Now()
	if config.UsePkg || config.UsePkgOnly {
		directory := config.BinpkgDir
		if directory == "" {
			directory = "/var/cache/binpkgs"
		}
		config.localBinaries = binpkg.NewLocalLookupForPlan(ctx, directory, config.RemoteBinpkgs)
		if inventory := config.BinaryInventory; inventory != nil {
			config.localBinaries = func(cp string) ([]*binpkg.BinPkgInfo, error) { return inventory[cp], ctx.Err() }
		}
	}
	if config.EmptyTree && ctx.Err() == nil {
		// Ignore installed satisfiers while solving, but retain the actual
		// slot occupants for replacement planning and approval.
		config.replacementGraph = g
		g = g.emptyTree()
	}
	limit := config.Backtrack
	if limit <= 0 {
		limit = 10
	}
	overrides := make(map[string]int)
	chargedDecisions := make(map[string]bool)
	visitedReplayStates := make(map[string]bool)
	var inputs replayInputs
	var history []BacktrackDecision
	remaining := limit
	for {
		visitedReplayStates[replayStateKey(overrides)] = true
		attemptConfig := config
		attemptConfig.Backtrack = remaining
		attemptConfig.exactBacktrackBudget = true
		result, err := resolveAttempt(ctx, g, targets, attemptConfig, overrides, chargedDecisions, started, &inputs)
		if result == nil {
			return result, err
		}
		if result.Incomplete != nil {
			return result, nil
		}
		remaining -= result.BacktrackLevel
		history = append(history, result.DecisionHistory...)
		for _, charged := range result.DecisionHistory {
			chargedDecisions[backtrackDecisionKey(charged.Kind, charged.Key, charged.From, charged.To)] = true
		}
		if err == nil && (result.Verified || len(result.Conflicts) == 0) {
			result.BacktrackLevel = limit - remaining
			result.DecisionHistory = append([]BacktrackDecision(nil), history...)
			return result, nil
		}
		if err == nil && len(result.cycleConsumers) != 0 {
			return result, nil
		}
		// Try one targeted retry before unrelated provider rewinds. Keep
		// the same roots and the original graph for both verification passes.
		if err == nil && remaining > 0 && len(overrides) == 0 && result.worldHolds != nil {
			remaining--
			attemptConfig.Backtrack = remaining
			history = append(history, BacktrackDecision{Kind: "phase-order", Key: "@world", From: "replace", To: "retain installed slots"})
			attemptConfig.heldSlots = result.worldHolds
			next, retryErr := resolveAttempt(ctx, g, targets, attemptConfig, nil, chargedDecisions, started, &inputs)
			if next != nil && next.Incomplete != nil {
				return next, nil
			}
			if next != nil {
				remaining -= next.BacktrackLevel
				history = append(history, next.DecisionHistory...)
				if retryErr == nil && result.acceptWorldRetry(next) {
					next.BacktrackLevel = limit - remaining
					next.DecisionHistory = history
					return next, nil
				}
			}
		}
		if hasTerminalTargetConflict(result.Conflicts) {
			// A missing direct set member cannot be repaired by changing an any-of,
			// provider, or transitive version choice. Preserve the complete first-pass
			// diagnostics instead of replaying the whole graph until the budget expires.
			result.BacktrackLevel = limit - remaining
			result.DecisionHistory = append([]BacktrackDecision(nil), history...)
			return result, nil
		}
		if remaining <= 0 {
			result.BacktrackLevel = limit - remaining
			result.DecisionHistory = append([]BacktrackDecision(nil), history...)
			if err != nil {
				return result, err
			}
			return result, nil
		}
		decision, next, replayPrefix, nextOverrides, ok := conflictReplay(result, config.CompleteGraph, visitedReplayStates)
		if !ok {
			result.BacktrackLevel = limit - remaining
			result.DecisionHistory = append([]BacktrackDecision(nil), history...)
			if err != nil {
				return result, err
			}
			return result, nil
		}
		if config.Jobs > 1 {
			if speculative, chosen, used, evaluations, ok := speculateReplayAlternatives(ctx, g, targets, config, replayPrefix, chargedDecisions, decision, remaining, started); ok {
				history = append(history, BacktrackDecision{
					Kind: "conflict-rewind", Key: decision.depKey,
					From: decision.label(decision.chosen), To: decision.label(chosen),
				})
				history = append(history, speculative.DecisionHistory...)
				remaining -= used
				speculative.BacktrackLevel = limit - remaining
				speculative.DecisionHistory = append([]BacktrackDecision(nil), history...)
				speculative.BranchEvaluations = append(evaluations, speculative.BranchEvaluations...)
				return speculative, nil
			}
		}
		overrides = nextOverrides
		remaining--
		history = append(history, BacktrackDecision{
			Kind: "conflict-rewind", Key: decision.depKey,
			From: decision.label(decision.chosen), To: decision.label(next),
		})
	}
}

func terminalVerificationFailure(result *ResolveResult) bool {
	if result == nil || len(result.Conflicts) == 0 || len(result.ConflictDetails) == 0 {
		return false
	}
	for _, detail := range result.ConflictDetails {
		if detail.Kind != "post-solve-verification" {
			return false
		}
	}
	return true
}

func hasTerminalTargetConflict(conflicts []string) bool {
	for _, conflict := range conflicts {
		if strings.Contains(conflict, "(world target)") || strings.Contains(conflict, "(system target)") {
			return true
		}
	}
	return false
}

type speculativeReplayResult struct {
	option int
	result *ResolveResult
	err    error
}

func speculateReplayAlternatives(ctx context.Context, g *DepGraph, targets []string, config ResolveConfig, overrides map[string]int, chargedDecisions map[string]bool, decision replayDecision, budget int, started time.Time) (*ResolveResult, int, int, []BranchEvaluation, bool) {
	var alternatives []int
	found := false
	for _, option := range decision.order {
		if option == decision.chosen {
			found = true
			continue
		}
		if found {
			alternatives = append(alternatives, option)
		}
	}
	if len(alternatives) < 2 || budget <= 1 {
		return nil, 0, 0, nil, false
	}
	// Reaching the Nth sibling costs at least N rewinds. Later siblings
	// cannot win even when their own resolution is free.
	alternatives = alternatives[:min(len(alternatives), budget)]
	workers := config.Jobs
	if workers > len(alternatives) {
		workers = len(alternatives)
	}
	jobs := make(chan int)
	results := make(chan speculativeReplayResult, len(alternatives))
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for option := range jobs {
				branchOverrides := make(map[string]int, len(overrides)+1)
				for key, value := range overrides {
					branchOverrides[key] = value
				}
				branchOverrides[decision.depKey] = option
				branchConfig := config
				branchConfig.Backtrack = budget - 1
				result, err := resolveAttempt(ctx, g, targets, branchConfig, branchOverrides, chargedDecisions, started, &replayInputs{})
				results <- speculativeReplayResult{option: option, result: result, err: err}
			}
		}()
	}
	go func() {
		for _, option := range alternatives {
			jobs <- option
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()
	byOption := make(map[int]speculativeReplayResult, len(alternatives))
	for result := range results {
		byOption[result.option] = result
	}
	evaluations := make([]BranchEvaluation, 0, len(alternatives))
	for _, option := range alternatives {
		candidate := byOption[option]
		evaluation := BranchEvaluation{DecisionKey: decision.depKey, Option: decision.label(option), Outcome: "error"}
		if candidate.result != nil {
			evaluation.BacktrackUsed = candidate.result.BacktrackLevel
			evaluation.Conflicts = append([]string(nil), candidate.result.Conflicts...)
			if candidate.result.Verified && candidate.err == nil {
				evaluation.Outcome = "verified"
			} else if candidate.err == nil {
				evaluation.Outcome = "conflict"
			}
		}
		evaluations = append(evaluations, evaluation)
	}
	for index, option := range alternatives {
		candidate := byOption[option]
		used := index + 1
		if candidate.result != nil {
			used += candidate.result.BacktrackLevel
		}
		if candidate.err == nil && candidate.result != nil && candidate.result.Verified && used <= budget {
			candidate.result.Metrics.ReplayBranches += uint64(len(alternatives))
			return candidate.result, option, used, evaluations, true
		}
	}
	return nil, 0, 0, evaluations, false
}

// replayInputs belongs to one ResolveContext and its immutable graph and
// profile. Speculative goroutines each get a private instance. Never share
// chosen versions, USE overrides or evaluated edges across attempts.
type replayInputs struct {
	fields    map[dependencyField]compiledField
	baseUSE   map[*VersionInfo]map[string]bool
	masks     map[*VersionInfo]portage.MaskStatus
	keywords  map[*VersionInfo]portage.KeywordStatus
	consumers map[string][]installedSlotOperatorDependent
}

func resolveAttempt(ctx context.Context, g *DepGraph, targets []string, config ResolveConfig, choiceOverrides map[string]int, chargedDecisions map[string]bool, started time.Time, inputs *replayInputs) (*ResolveResult, error) {
	if g == nil {
		return nil, fmt.Errorf("resolve: no dependency graph provided (internal error)")
	}
	if config.Backtrack <= 0 && !config.exactBacktrackBudget {
		config.Backtrack = 10
	}

	if inputs.fields == nil {
		inputs.fields = make(map[dependencyField]compiledField)
		inputs.baseUSE = make(map[*VersionInfo]map[string]bool)
		inputs.masks = make(map[*VersionInfo]portage.MaskStatus)
		inputs.keywords = make(map[*VersionInfo]portage.KeywordStatus)
		inputs.consumers = make(map[string][]installedSlotOperatorDependent)
	}
	r := &resolver{
		parsedDependencies:    inputs.fields,
		bindingCandidates:     inputs.consumers,
		ctx:                   ctx,
		started:               started,
		phase:                 "target-expansion",
		graph:                 g,
		config:                config,
		installed:             make(map[string]*PkgAction),
		toInstall:             make(map[string]*PkgAction),
		actionOwners:          make(map[string]map[string]bool),
		rootActionKeys:        make(map[string]bool),
		toUninstall:           make(map[string]*PkgAction),
		conflicts:             []string{},
		seenDeps:              make(map[string]bool),
		activeDeps:            make(map[string]int),
		selectedCPs:           make(map[string]bool),
		explicitTargets:       make(map[string]bool),
		directTargets:         make(map[string]bool),
		dependencyProvenance:  make(map[string][]dependencyOrigin),
		worldTargets:          make(map[string]bool),
		onlyDepsTargets:       make(map[string]bool),
		constraints:           make(map[string][]*atom.Atom),
		constraintCauses:      make(map[string][]ConflictRequirement),
		useOverrides:          make(map[string]map[string]bool),
		useChangeSeen:         make(map[string]bool),
		baseUseByVersion:      inputs.baseUSE,
		effectiveNodeUseCache: make(map[string]map[string]bool),
		maskCache:             inputs.masks,
		keywordCache:          inputs.keywords,
		candidateCache:        make(map[string]candidateCacheEntry),
		implicitUsePrefixes:   normalizedImplicitUsePrefixes(config.PortageConfig),
		portageConfig:         config.PortageConfig,
		choiceOverrides:       choiceOverrides,
		chargedDecisions:      chargedDecisions,
		worldSet:              config.WorldSet,
		systemSet:             config.SystemSet,
	}
	if len(inputs.baseUSE) > 0 && config.PortageConfig != nil {
		r.implicitIUSE = config.PortageConfig.ImplicitIUSE()
	}
	var allocationStart runtime.MemStats
	runtime.ReadMemStats(&allocationStart)
	r.allocationStartCount, r.allocationStartBytes = allocationStart.Mallocs, allocationStart.TotalAlloc
	for _, target := range targets {
		if strings.HasPrefix(target, "@") {
			r.setScoped = true
			r.worldScoped = r.worldScoped || target == "@world"
		}
	}

	r.backtrackRemaining = config.Backtrack
	if err := r.checkContext(); err != nil {
		return r.incompleteResult(err), nil
	}

	// step 1: parse and expand targets
	targetAtoms, err := r.expandTargets(targets)
	if err != nil {
		if config.KeepGoing {
			return r.buildResult()
		}
		return nil, fmt.Errorf("resolve: failed to determine which packages to install: %w", err)
	}
	r.targetAtoms = targetAtoms
	r.pinnedWorld = r.worldPins(targetAtoms)
	if config.OnlyDeps {
		for _, target := range targetAtoms {
			r.onlyDepsTargets[target.CP()] = true
		}
	}

	// A successfully expanded empty set still needs ordinary verification.
	// Never run unrelated complete-graph repairs just because a set was empty.
	if len(targetAtoms) == 0 && !r.setScoped {
		return r.buildResult()
	}

	if config.NoDeps {
		return r.planExplicitTargetsOnly(targetAtoms, config.Oneshot)
	}

	targetCPs := make(map[string]bool)
	for _, t := range targetAtoms {
		targetCPs[t.CP()] = true
	}

	// step 2-6: build the install plan with backtracking
	phaseStarted := time.Now()
	r.phase = "candidate-search"
	err = r.resolveTargets(targetAtoms)
	r.metrics.Search = time.Since(phaseStarted)
	if err != nil {
		if ctx.Err() != nil {
			return r.incompleteResult(ctx.Err()), nil
		}
		if config.KeepGoing {
			return r.buildResult()
		}
		result, _ := r.buildResult()
		return result, fmt.Errorf("resolve: dependency resolution failed: %w", err)
	}
	if !config.EmptyTree && config.Deep && (config.Update || config.NewUse || config.ChangedUse || config.ChangedDeps) {
		r.phase = "direct-update-refresh"
		phaseStarted = time.Now()
		if err := r.refreshCommittedDirectUpdates(); err != nil {
			r.metrics.DirectUpdateRefresh = time.Since(phaseStarted)
			if ctx.Err() != nil {
				return r.incompleteResult(ctx.Err()), nil
			}
			if !config.KeepGoing {
				return nil, fmt.Errorf("resolve: refresh committed dependency updates: %w", err)
			}
			r.conflicts = append(r.conflicts, err.Error())
		}
		if config.NewUse {
			if err := r.refreshPlannedParentNewUseDependencies(); err != nil {
				if !config.KeepGoing {
					return nil, fmt.Errorf("resolve: refresh planned-parent --newuse dependencies: %w", err)
				}
				r.conflicts = append(r.conflicts, err.Error())
			}
		}
		r.metrics.DirectUpdateRefresh = time.Since(phaseStarted)
	}
	r.warnSkippedUpdatesDueToConstraints()
	if config.OnlyDeps {
		for key, action := range r.toInstall {
			if action != nil && action.Atom != nil && targetCPs[action.Atom.CP()] {
				r.deleteInstall(key)
			}
		}
	}

	// step 5: rebuild := consumers when their provider's sub-slot changes.
	// CompleteGraph also repairs bindings that were stale before this request.
	if len(targetAtoms) > 0 && (config.CompleteGraph || config.RebuildConsumers && !config.EmptyTree && !config.OnlyDeps && !config.BuildPkgOnly && !config.FetchOnly) {
		r.phase = "complete-graph"
		phaseStarted = time.Now()
		r.processCompleteGraph()
		r.metrics.CompleteGraph = time.Since(phaseStarted)
		if ctx.Err() != nil {
			return r.incompleteResult(ctx.Err()), nil
		}
	}

	// A candidate search is not a proof that the resulting installed state is
	// coherent. Validate the overlaid transaction before it can be executed.
	phaseStarted = time.Now()
	r.phase = "verification"
	r.verifyPlannedState()
	r.metrics.Verification = time.Since(phaseStarted)
	if ctx.Err() != nil {
		return r.incompleteResult(ctx.Err()), nil
	}

	// step 6: topologically sort install actions
	phaseStarted = time.Now()
	r.phase = "plan-ordering"
	install := mapToSlice(r.toInstall)
	r.enrichInstalledActionContext(install)
	r.prepareBlockOrder(install)
	uninstall := r.planDepartures(install)
	install = r.sortPlannedActions(install)
	r.validateBlockOrder(install)
	r.decorateActionsForDisplay(install)
	r.validatePlanOrder(install, uninstall...)
	r.metrics.Sort = time.Since(phaseStarted)
	if ctx.Err() != nil {
		return r.incompleteResult(ctx.Err()), nil
	}
	r.snapshotAllocations()

	order := r.worldOrderAlternatives(targets, targetAtoms, install, uninstall)
	return &ResolveResult{
		Install:            install,
		Uninstall:          uninstall,
		Conflicts:          r.conflicts,
		Warnings:           r.warnings,
		WarningDiagnostics: append([]WarningDiagnostic(nil), r.warningDiagnostics...),
		BacktrackLevel:     config.Backtrack - r.backtrackRemaining,
		DecisionHistory:    append([]BacktrackDecision(nil), r.decisionHistory...),
		Metrics:            r.metrics,
		ConflictDetails:    r.conflictDetails,
		DecisionLedger:     r.buildDecisionLedger(install, uninstall),
		Verified:           len(r.conflicts) == 0,
		Verification: func() string {
			if len(r.conflicts) == 0 {
				return VerificationVerified
			}
			return VerificationFailed
		}(),
		retryChoices:     r.replayForConflicts(order.subjects),
		worldHolds:       order.holds,
		cycleConsumers:   order.consumers,
		ReplacementCycle: order.cycle,
	}, nil
}

// --nodeps selects only explicit targets and never enters whole-graph
// verification or replacement cycle recovery.
func (r *resolver) planExplicitTargetsOnly(targetAtoms []*atom.Atom, oneshot bool) (*ResolveResult, error) {
	for _, target := range targetAtoms {
		cp := target.CP()
		node := r.graph.Packages[cp]
		if node == nil {
			if r.config.KeepGoing {
				continue
			}
			return nil, fmt.Errorf("resolve: package %s is not available in the repository", cp)
		}

		vi := r.findMatchingVersion(node, target)
		if vi == nil {
			if !r.config.KeepGoing {
				return nil, fmt.Errorf("resolve: no installable version found for %s", target)
			}
			continue
		}
		if r.versionExcluded(node, vi) {
			continue
		}
		action := mergeAction(vi.Version, node.GetInstalledVersionForSlot(vi.Slot))
		reason := "explicit (nodeps)"
		if oneshot {
			reason = "explicit (oneshot, nodeps)"
		}
		selection, selectErr := r.selectMergeType(node, vi)
		if selectErr != nil {
			if !r.config.KeepGoing {
				return nil, fmt.Errorf("resolve: %w", selectErr)
			}
			r.conflicts = append(r.conflicts, selectErr.Error())
			continue
		}
		r.setInstall(versionActionKey(cp, vi), &PkgAction{
			Atom:   bestVersionAtom(node.Atom, vi),
			Action: action,
			Reason: reason,
			Slot:   vi.Slot, Subslot: vi.Subslot, Repository: vi.Repository,
			RepositoryPath: vi.RepositoryPath, EAPI: vi.EAPI, SrcURI: vi.SrcURI, Restrict: vi.Restrict, Properties: vi.Properties,
			SourceMetadataSHA256: vi.sourceFingerprint(), IUse: vi.IUse, UseFlags: r.candidateUseFlags(node, vi),
			MergeType: selection.kind, BinaryPath: selection.path, RemoteBinary: selection.remote,
			BinaryMetadataSHA256: selection.metadata, BinaryRuntime: selection.runtime,
		})
	}
	return r.buildResult()
}

// warnSkippedUpdatesDueToConstraints reports repository updates which were
// considered inside the committed dependency closure but could not replace an
// installed package because an accumulated dependency atom rejected them.
// These are non-fatal, but silently omitting them makes an apparently complete
// update plan misleading.
func (r *resolver) warnSkippedUpdatesDueToConstraints() {
	keys := make([]string, 0, len(r.constraints))
	for key := range r.constraints {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		cp, slot, ok := strings.Cut(key, "|")
		if !ok {
			continue
		}
		node := r.graph.Packages[cp]
		if node == nil {
			continue
		}
		installed := node.GetInstalledVersionForSlot(slot)
		if installed == nil || installed.Version == nil {
			continue
		}
		var best *VersionInfo
		for _, candidate := range node.Versions {
			if candidate == nil || !candidate.Available || candidate.Version == nil || candidate.Slot != slot ||
				r.versionMaskStatus(node, candidate).Masked || !r.versionKeywordAccepted(node, candidate) {
				continue
			}
			if betterVersionCandidate(candidate, best) {
				best = candidate
			}
		}
		if best == nil || best.Version.Compare(installed.Version) <= 0 {
			continue
		}
		var rejected []string
		flags := r.candidateUseFlags(node, best)
		for index, constraint := range r.constraints[key] {
			if versionAtomMatches(node.Atom, constraint, best, flags) {
				continue
			}
			text := constraint.String()
			if index < len(r.constraintCauses[key]) && r.constraintCauses[key][index].Reason != "" {
				text += " required by " + r.constraintCauses[key][index].Reason
			}
			rejected = append(rejected, text)
		}
		if len(rejected) == 0 {
			continue
		}
		sort.Strings(rejected)
		candidate := cp + "-" + best.Version.Raw
		if best.Repository != "" {
			candidate += "::" + best.Repository
		}
		summary := fmt.Sprintf("skipped update %s: conflicts with %s",
			candidate, strings.Join(rejected, "; "))
		r.warnings = append(r.warnings, summary)
		for index, constraint := range r.constraints[key] {
			if versionAtomMatches(node.Atom, constraint, best, flags) {
				continue
			}
			source := constraint.String()
			start, end := warningAtomSpan(source)
			annotation := "dependency constraint excludes this update"
			blocker := ""
			blockerCPV := ""
			if index < len(r.constraintCauses[key]) && r.constraintCauses[key][index].Reason != "" {
				reason := r.constraintCauses[key][index].Reason
				if after, ok := strings.CutPrefix(reason, "dependency of "); ok {
					annotation = "required by " + after
					blocker = after
					blockerCPV = r.installedCPV(after)
				} else {
					annotation = "required by " + reason
				}
			}
			r.warningDiagnostics = append(r.warningDiagnostics, WarningDiagnostic{
				Summary: summary,
				Message: candidate + " was skipped because an installed dependency requires:",
				Source:  source, Start: start, End: end, Annotation: annotation,
				Blocker:    blocker,
				BlockerCPV: blockerCPV,
			})
		}
	}
}

func (r *resolver) installedCPV(cp string) string {
	node := r.graph.Packages[cp]
	if node == nil {
		return ""
	}
	var installed []*VersionInfo
	for _, version := range node.Versions {
		if version != nil && version.Installed && version.Version != nil {
			installed = append(installed, version)
		}
	}
	if len(installed) == 0 {
		return ""
	}
	sort.Slice(installed, func(i, j int) bool {
		return installed[i].Version.Compare(installed[j].Version) > 0
	})
	return cp + "-" + installed[0].Version.Raw
}

func warningAtomSpan(source string) (int, int) {
	return 0, len(source)
}

func (r *resolver) checkContext() error {
	r.metrics.CancellationChecks++
	if r.ctx == nil {
		return nil
	}
	return r.ctx.Err()
}

func (r *resolver) snapshotAllocations() {
	if r.allocationStartCount == 0 && r.allocationStartBytes == 0 {
		return
	}
	var current runtime.MemStats
	runtime.ReadMemStats(&current)
	if current.Mallocs >= r.allocationStartCount {
		r.metrics.Allocations = current.Mallocs - r.allocationStartCount
	}
	if current.TotalAlloc >= r.allocationStartBytes {
		r.metrics.AllocatedBytes = current.TotalAlloc - r.allocationStartBytes
	}
}

func (r *resolver) incompleteResult(cause error) *ResolveResult {
	r.snapshotAllocations()
	backtracks := r.config.Backtrack - r.backtrackRemaining
	if backtracks < 0 {
		backtracks = 0
	}
	kind := "cancelled"
	if cause == context.DeadlineExceeded {
		kind = "timeout"
	}
	return &ResolveResult{
		Conflicts:          []string{fmt.Sprintf("resolver %s during %s: %v", kind, r.phase, cause)},
		Warnings:           append([]string(nil), r.warnings...),
		WarningDiagnostics: append([]WarningDiagnostic(nil), r.warningDiagnostics...),
		BacktrackLevel:     backtracks,
		DecisionHistory:    append([]BacktrackDecision(nil), r.decisionHistory...),
		Metrics:            r.metrics,
		ConflictDetails:    append([]ConflictDetail(nil), r.conflictDetails...),
		Verified:           false,
		Verification:       VerificationIncomplete,
		Incomplete: &IncompleteCause{Kind: kind, Phase: r.phase, Elapsed: time.Since(r.started),
			DecisionsUsed: len(r.decisionHistory), BacktracksUsed: backtracks, Message: cause.Error()},
	}
}

// VerifyTransaction validates an already constructed install/removal overlay.
// Removal-oriented commands use this entry point so they receive the same
// whole-state dependency, blocker, slot, USE, provider, and root-domain checks
// as ordinary resolution before a transaction can become executable.
func VerifyTransaction(g *DepGraph, installs, removals []PkgAction, config ResolveConfig) (*ResolveResult, error) {
	if g == nil {
		return nil, fmt.Errorf("resolve: no dependency graph provided (internal error)")
	}
	// Certify exactly the supplied transaction. Repairs would change the
	// overlaid plan without being returned to the caller, and dynamic repository
	// dependencies can hide the ABI bindings of consumers that remain installed.
	config.CompleteGraph = false
	config.DynamicDeps = false
	installs = append([]PkgAction(nil), installs...)
	removals = append([]PkgAction(nil), removals...)
	r := &resolver{
		graph:                g,
		config:               config,
		installed:            make(map[string]*PkgAction),
		toInstall:            make(map[string]*PkgAction),
		actionOwners:         make(map[string]map[string]bool),
		rootActionKeys:       make(map[string]bool),
		toUninstall:          make(map[string]*PkgAction),
		seenDeps:             make(map[string]bool),
		activeDeps:           make(map[string]int),
		selectedCPs:          make(map[string]bool),
		explicitTargets:      make(map[string]bool),
		directTargets:        make(map[string]bool),
		dependencyProvenance: make(map[string][]dependencyOrigin),
		worldTargets:         make(map[string]bool),
		constraints:          make(map[string][]*atom.Atom),
		constraintCauses:     make(map[string][]ConflictRequirement),
		useOverrides:         make(map[string]map[string]bool),
		useChangeSeen:        make(map[string]bool),
		maskCache:            make(map[*VersionInfo]portage.MaskStatus),
		keywordCache:         make(map[*VersionInfo]portage.KeywordStatus),
		implicitUsePrefixes:  normalizedImplicitUsePrefixes(config.PortageConfig),
		portageConfig:        config.PortageConfig,
		worldSet:             config.WorldSet,
		systemSet:            config.SystemSet,
		exactTransaction:     true,
	}
	for i := range installs {
		action := installs[i]
		if err := completeInstallIdentity(g, &action); err != nil {
			return nil, fmt.Errorf("resolve: install action %d: %w", i, err)
		}
		installs[i] = action
		r.toInstall[actionVersionKey(&action)] = &action
	}
	for i := range removals {
		if removals[i].Atom == nil {
			return nil, fmt.Errorf("resolve: removal action %d has no atom", i)
		}
		if err := completeRemovalIdentity(g, &removals[i]); err != nil {
			return nil, fmt.Errorf("resolve: removal action %d: %w", i, err)
		}
		r.toUninstall[actionVersionKey(&removals[i])] = &removals[i]
	}
	started := time.Now()
	r.verifyPlannedState()
	// Reconstruct the expected early removals independently. Never repair
	// the supplied plan while certifying its exact order.
	expected := slices.Clone(installs)
	r.prepareBlockOrder(expected)
	if len(removals) > 1 && slices.ContainsFunc(expected, func(a PkgAction) bool { return len(a.BeforeBuildRemovals) > 0 }) {
		r.planDepartures(expected)
	}
	for i, a := range installs {
		if !slices.Equal(a.BeforeBuildRemovals, expected[i].BeforeBuildRemovals) {
			r.conflicts = append(r.conflicts, fmt.Sprintf("strong blocker: invalid pre-build removals for %s", a.Atom.CPV()))
		}
	}
	r.validateBlockOrder(installs)
	r.validatePlanOrder(installs, removals...)
	r.metrics.Verification = time.Since(started)
	return &ResolveResult{
		Install: installs, Uninstall: removals,
		Conflicts: r.conflicts, Warnings: r.warnings,
		WarningDiagnostics: append([]WarningDiagnostic(nil), r.warningDiagnostics...),
		ConflictDetails:    r.conflictDetails, Metrics: r.metrics,
		DecisionLedger: r.buildDecisionLedger(installs, removals),
		Verified:       len(r.conflicts) == 0,
		Verification: func() string {
			if len(r.conflicts) == 0 {
				return VerificationVerified
			}
			return VerificationFailed
		}(),
	}, nil
}

func completeInstallIdentity(g *DepGraph, action *PkgAction) error {
	if g == nil || action == nil || action.Atom == nil || action.Atom.Version == nil {
		return fmt.Errorf("exact package identity is required")
	}
	node := g.Packages[action.Atom.CP()]
	if node == nil {
		return fmt.Errorf("package %s is not available", action.Atom.CP())
	}
	var matches []*VersionInfo
	for _, vi := range node.Versions {
		if installIdentityMatches(action, vi) {
			matches = append(matches, vi)
		}
	}
	if len(matches) != 1 {
		return fmt.Errorf("exact install %s matched %d repository/slot identities", action.Atom, len(matches))
	}
	action.Repository, action.Slot, action.Subslot = matches[0].Repository, matches[0].Slot, matches[0].Subslot
	return nil
}

func installIdentityMatches(action *PkgAction, vi *VersionInfo) bool {
	return vi != nil && vi.Version != nil && vi.Version.Raw == action.Atom.Version.Raw &&
		(action.Repository == "" || vi.Repository == action.Repository) &&
		(action.Atom.Repo == "" || vi.Repository == action.Atom.Repo) &&
		(action.Slot == "" || vi.Slot == action.Slot) &&
		(action.Atom.Slot == "" || vi.Slot == action.Atom.Slot) &&
		(action.Subslot == "" || atom.EffectiveSubslot(vi.Slot, vi.Subslot) == action.Subslot) &&
		(action.Atom.Subslot == "" || atom.EffectiveSubslot(vi.Slot, vi.Subslot) == action.Atom.Subslot)
}

func completeRemovalIdentity(g *DepGraph, action *PkgAction) error {
	if g == nil || action == nil || action.Atom == nil || action.Atom.Version == nil {
		return fmt.Errorf("exact installed package identity is required")
	}
	node := g.Packages[action.Atom.CP()]
	if node == nil {
		return fmt.Errorf("package %s is not installed", action.Atom.CP())
	}
	var matches []*VersionInfo
	for _, vi := range node.Versions {
		if vi == nil || !vi.Installed || vi.Version == nil || vi.Version.Raw != action.Atom.Version.Raw {
			continue
		}
		if action.Repository != "" && vi.Repository != action.Repository {
			continue
		}
		if action.Slot != "" && vi.Slot != action.Slot {
			continue
		}
		matches = append(matches, vi)
	}
	if len(matches) != 1 {
		return fmt.Errorf("exact removal %s matched %d installed repository/slot identities", action.Atom, len(matches))
	}
	if strings.TrimSpace(action.Reason) == "" {
		action.Reason = "explicit removal"
		if len(action.RemovalBefore) > 0 {
			action.Reason = "blocker removal"
		}
	}
	action.Repository = matches[0].Repository
	action.Slot = matches[0].Slot
	action.Subslot = matches[0].Subslot
	return nil
}

type dependencyField struct {
	raw, eapi string
	origin    depstring.DependencyOrigin
	post      bool
}

type resolver struct {
	bindingCandidates    map[string][]installedSlotOperatorDependent
	departureOrder       map[string][]string
	firmDepartures       map[[2]string]bool // removal waits that Portage mode must also keep
	phaseFailures        []int
	blockOrder           map[string][]string
	pinnedWorld          map[string]*VersionInfo
	useIndex             *portage.UseIndex
	parsedDependencies   map[dependencyField]compiledField
	ctx                  context.Context
	started              time.Time
	phase                string
	allocationStartCount uint64
	allocationStartBytes uint64
	graph                *DepGraph
	config               ResolveConfig
	worldSet             *WorldSet
	systemSet            *WorldSet
	targetAtoms          []*atom.Atom
	installed            map[string]*PkgAction // CPV -> action
	toInstall            map[string]*PkgAction // CPV -> action
	toUninstall          map[string]*PkgAction // CPV -> action
	// installKeys lists every key ever scheduled for a package. Deleted and
	// rolled-back entries remain, so check each one against toInstall.
	installKeys           map[string][]string
	constraintText        map[*atom.Atom]string
	licenseAccepted       map[licenseKey]bool
	owners                ownerIndex
	actionOwners          map[string]map[string]bool // action key -> parent version dependency keys
	rootActionKeys        map[string]bool            // exact actions selected at target depth
	conflicts             []string
	warnings              []string
	warningDiagnostics    []WarningDiagnostic
	seenDeps              map[string]bool
	activeDeps            map[string]int
	dependencyPath        []string
	selectedCPs           map[string]bool     // final target/dependency closure
	rebuildTargets        map[*atom.Atom]bool // direct members of explicit rebuild sets only
	explicitTargets       map[string]bool     // root targets, including generated rebuild sets
	directTargets         map[string]bool     // package atoms named directly by the user
	dependencyProvenance  map[string][]dependencyOrigin
	verificationSubjects  []string
	worldTargets          map[string]bool // atoms selected by the user world set
	onlyDepsTargets       map[string]bool // argument packages receiving --onlydeps policy
	backtrackRemaining    int
	decisionHistory       []BacktrackDecision
	choiceOverrides       map[string]int
	chargedDecisions      map[string]bool
	replayChoices         []replayDecision
	constraints           map[string][]*atom.Atom // accumulated requirements by CP|slot
	constraintCauses      map[string][]ConflictRequirement
	conflictDetails       []ConflictDetail
	useOverrides          map[string]map[string]bool
	useChangeSeen         map[string]bool
	baseUseByVersion      map[*VersionInfo]map[string]bool
	baseUseCache          map[string]map[string]bool // retained for fixture/source compatibility; superseded by baseUseByVersion
	versionKeyCache       map[*VersionInfo]string
	effectiveNodeUseCache map[string]map[string]bool
	maskCache             map[*VersionInfo]portage.MaskStatus
	keywordCache          map[*VersionInfo]portage.KeywordStatus
	candidateCache        map[string]candidateCacheEntry
	implicitUsePrefixes   []string
	implicitIUSE          []string
	useOverrideGeneration uint64
	pendingConstraint     *atom.Atom // unpinned dependency behind an internally pinned candidate
	pendingReason         string
	pendingDomain         DependencyDomain
	portageConfig         *portage.Config
	metrics               ResolveMetrics
	transactions          []*resolverTransaction
	setScoped             bool // A set target excludes unrelated installed orphans
	worldScoped           bool // other sets must still protect the rest of @world
	exactTransaction      bool // certify supplied actions without repairs or depclean waivers
}

type dependencyOrigin struct {
	parent    string
	condition string
}

func (r *resolver) warnRetainedInstalled(node *PkgNode, constraint *atom.Atom, installed *VersionInfo) {
	cp, version := node.Atom.CP(), installed.Version.Raw
	var blocked []string
	for _, candidate := range node.Versions {
		if candidate == nil || !candidate.Available ||
			!versionAtomMatches(node.Atom, constraint, candidate, r.candidateUseFlags(node, candidate)) {
			continue
		}
		var reasons []string
		if r.versionExcluded(node, candidate) {
			reasons = append(reasons, "--exclude")
		}
		if r.versionMaskStatus(node, candidate).Masked {
			reasons = append(reasons, "package masking")
		}
		if !r.versionKeywordAccepted(node, candidate) {
			reasons = append(reasons, "keyword acceptance")
		}
		if len(reasons) == 0 {
			// Retaining an installed version newer than the indexed ebuilds
			// does not mean the selection has no repository candidates.
			return
		}
		blocked = append(blocked, reasons...)
	}
	if len(blocked) != 0 {
		prefix := "retaining installed dependency " + cp + "-" + version
		if r.worldTargets[cp] {
			prefix = "world selection " + constraint.String() + "; retained installed " + cp + "-" + version
		}
		r.warnings = append(r.warnings, fmt.Sprintf(
			"%s; matching repository candidates are blocked by current policy (%s)",
			prefix, strings.Join(nonemptySortedUnique(blocked), "; "),
		))
		return
	}
	if r.worldTargets[cp] {
		r.warnings = append(r.warnings, fmt.Sprintf(
			"world selection %s has no installable repository candidate; retained installed %s-%s (run arise index after external repository updates; after confirming it is obsolete, run: arise deselect %s)",
			constraint.String(), cp, version, cp,
		))
		return
	}
	r.warnings = append(r.warnings, fmt.Sprintf(
		"retaining installed dependency %s-%s because no matching repository candidate is currently installable",
		cp, version,
	))
}

func (r *resolver) consumeBacktrack(kind, key, from, to string) error {
	decisionKey := backtrackDecisionKey(kind, key, from, to)
	if r.chargedDecisions[decisionKey] {
		return nil
	}
	// A complete-graph verification pass can rediscover the same repair before
	// the current resolve attempt returns its ledger to ResolveContext.  Do not
	// charge that identical decision once per verifier pass.  Consult the local
	// history rather than mutating chargedDecisions here: local history is
	// transaction-aware and is truncated when speculative work rolls back.
	for _, decision := range r.decisionHistory {
		if backtrackDecisionKey(decision.Kind, decision.Key, decision.From, decision.To) == decisionKey {
			return nil
		}
	}
	if r.backtrackRemaining <= 0 {
		return fmt.Errorf("backtrack limit exhausted while revising %s from %s to %s", key, from, to)
	}
	r.backtrackRemaining--
	r.decisionHistory = append(r.decisionHistory, BacktrackDecision{Kind: kind, Key: key, From: from, To: to})
	return nil
}

func backtrackDecisionKey(kind, key, from, to string) string {
	return kind + "\x00" + key + "\x00" + from + "\x00" + to
}

type replayDecision struct {
	subjects []string
	related  bool
	kind     string
	depKey   string
	chosen   int
	order    []int
	labels   map[int]string
}

func (d replayDecision) label(option int) string {
	if label := d.labels[option]; label != "" {
		return label
	}
	return fmt.Sprintf("alternative %d", option+1)
}

func nextReplayChoice(decisions []replayDecision) (replayDecision, int, bool) {
	for i := len(decisions) - 1; i >= 0; i-- {
		decision := decisions[i]
		for position, option := range decision.order {
			if option == decision.chosen && position+1 < len(decision.order) {
				return decision, decision.order[position+1], true
			}
		}
	}
	return replayDecision{}, 0, false
}

// nextUnvisitedReplayState advances the deepest decision that has an
// unexplored alternative. Overrides below that decision are discarded: they
// belong to the branch being rewound and must not leak into its sibling.
func nextUnvisitedReplayState(decisions []replayDecision, visited map[string]bool) (replayDecision, int, map[string]int, map[string]int, bool) {
	return findReplayState(decisions, visited, false)
}

func findReplayState(decisions []replayDecision, visited map[string]bool, relatedOnly bool) (replayDecision, int, map[string]int, map[string]int, bool) {
	for i := len(decisions) - 1; i >= 0; i-- {
		decision := decisions[i]
		if relatedOnly && !decision.related {
			continue
		}
		position := slices.Index(decision.order, decision.chosen)
		if position < 0 || position+1 == len(decision.order) {
			continue
		}
		prefix := make(map[string]int, i)
		for _, ancestor := range decisions[:i] {
			prefix[ancestor.depKey] = ancestor.chosen
		}
		for _, option := range decision.order[position+1:] {
			candidate := cloneChoiceOverrides(prefix)
			candidate[decision.depKey] = option
			if !visited[replayStateKey(candidate)] {
				return decision, option, prefix, candidate, true
			}
		}
	}
	return replayDecision{}, 0, nil, nil, false
}

func cloneChoiceOverrides(src map[string]int) map[string]int {
	dst := make(map[string]int, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

func replayStateKey(overrides map[string]int) string {
	keys := make([]string, 0, len(overrides))
	for key := range overrides {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var state strings.Builder
	for _, key := range keys {
		state.WriteString(strconv.Itoa(len(key)))
		state.WriteByte(':')
		state.WriteString(key)
		state.WriteByte('=')
		state.WriteString(strconv.Itoa(overrides[key]))
		state.WriteByte(';')
	}
	return state.String()
}

func (r *resolver) recordReplayChoice(decision replayDecision) {
	for index := len(r.replayChoices) - 1; index >= 0; index-- {
		existing := r.replayChoices[index]
		if existing.depKey == decision.depKey && existing.chosen == decision.chosen {
			return
		}
	}
	r.replayChoices = append(r.replayChoices, decision)
}

type actionUndo struct {
	value  *PkgAction
	exists bool
}
type boolUndo struct {
	value  bool
	exists bool
}
type constraintsUndo struct {
	value  []*atom.Atom
	exists bool
}
type constraintCausesUndo struct {
	value  []ConflictRequirement
	exists bool
}
type useOverrideUndo struct {
	value  map[string]bool
	exists bool
}
type stringSetUndo struct {
	value  map[string]bool
	exists bool
}

// resolverTransaction records only keys changed by a speculative branch.
// Nested transactions log mutations in every active parent, so committing an
// inner branch still leaves the outer branch fully reversible.
type resolverTransaction struct {
	originLengths      map[string]int
	install            map[string]actionUndo
	uninstall          map[string]actionUndo
	seenDeps           map[string]boolUndo
	selectedCPs        map[string]boolUndo
	constraints        map[string]constraintsUndo
	constraintCauses   map[string]constraintCausesUndo
	useOverrides       map[string]useOverrideUndo
	useChangeSeen      map[string]boolUndo
	actionOwners       map[string]stringSetUndo
	conflictsLen       int
	warningsLen        int
	replayChoicesLen   int
	pendingConstraint  *atom.Atom
	pendingReason      string
	conflictDetailsLen int
	backtrackRemaining int
	decisionHistoryLen int
}

func cloneBoolMap(src map[string]bool) map[string]bool {
	dst := make(map[string]bool, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

func (r *resolver) beginTransaction() *resolverTransaction {
	tx := &resolverTransaction{
		install: make(map[string]actionUndo), uninstall: make(map[string]actionUndo),
		seenDeps: make(map[string]boolUndo), selectedCPs: make(map[string]boolUndo), constraints: make(map[string]constraintsUndo),
		constraintCauses: make(map[string]constraintCausesUndo),
		useOverrides:     make(map[string]useOverrideUndo), useChangeSeen: make(map[string]boolUndo),
		actionOwners: make(map[string]stringSetUndo),
		conflictsLen: len(r.conflicts), warningsLen: len(r.warnings), replayChoicesLen: len(r.replayChoices),
		pendingConstraint: r.pendingConstraint, pendingReason: r.pendingReason,
		conflictDetailsLen: len(r.conflictDetails), backtrackRemaining: r.backtrackRemaining,
		decisionHistoryLen: len(r.decisionHistory),
	}
	r.transactions = append(r.transactions, tx)
	return tx
}

func (r *resolver) commitTransaction(tx *resolverTransaction) {
	if len(r.transactions) == 0 || r.transactions[len(r.transactions)-1] != tx {
		panic("resolve: transaction commit out of order")
	}
	r.transactions = r.transactions[:len(r.transactions)-1]
}

func (r *resolver) rollbackTransaction(tx *resolverTransaction) {
	if len(r.transactions) == 0 || r.transactions[len(r.transactions)-1] != tx {
		panic("resolve: transaction rollback out of order")
	}
	r.transactions = r.transactions[:len(r.transactions)-1]
	for cp, length := range tx.originLengths {
		if length == 0 {
			delete(r.dependencyProvenance, cp)
		} else {
			r.dependencyProvenance[cp] = r.dependencyProvenance[cp][:length]
		}
	}
	r.metrics.UndoLogOperations += uint64(len(tx.originLengths) + len(tx.install) + len(tx.uninstall) + len(tx.seenDeps) + len(tx.selectedCPs) + len(tx.constraints) + len(tx.constraintCauses) + len(tx.useOverrides) + len(tx.useChangeSeen) + len(tx.actionOwners))
	for key, undo := range tx.install {
		if undo.exists {
			r.toInstall[key] = undo.value
		} else {
			delete(r.toInstall, key)
		}
	}
	for key, undo := range tx.uninstall {
		if undo.exists {
			r.toUninstall[key] = undo.value
		} else {
			delete(r.toUninstall, key)
		}
	}
	for key, undo := range tx.seenDeps {
		if undo.exists {
			r.seenDeps[key] = undo.value
		} else {
			delete(r.seenDeps, key)
		}
	}
	for key, undo := range tx.selectedCPs {
		if undo.exists {
			r.selectedCPs[key] = undo.value
		} else {
			delete(r.selectedCPs, key)
		}
	}
	for key, undo := range tx.constraints {
		if undo.exists {
			r.constraints[key] = undo.value
		} else {
			delete(r.constraints, key)
		}
	}
	for key, undo := range tx.constraintCauses {
		if undo.exists {
			r.constraintCauses[key] = undo.value
		} else {
			delete(r.constraintCauses, key)
		}
	}
	for key, undo := range tx.useOverrides {
		if undo.exists {
			r.useOverrides[key] = undo.value
		} else {
			delete(r.useOverrides, key)
		}
	}
	if len(tx.useOverrides) != 0 {
		r.useOverrideGeneration++
	}
	for key, undo := range tx.useChangeSeen {
		if undo.exists {
			r.useChangeSeen[key] = undo.value
		} else {
			delete(r.useChangeSeen, key)
		}
	}
	for key, undo := range tx.actionOwners {
		if undo.exists {
			r.actionOwners[key] = undo.value
		} else {
			delete(r.actionOwners, key)
		}
	}
	r.conflicts = r.conflicts[:tx.conflictsLen]
	r.warnings = r.warnings[:tx.warningsLen]
	r.replayChoices = r.replayChoices[:tx.replayChoicesLen]
	r.pendingConstraint = tx.pendingConstraint
	r.pendingReason = tx.pendingReason
	r.conflictDetails = r.conflictDetails[:tx.conflictDetailsLen]
	r.backtrackRemaining = tx.backtrackRemaining
	r.decisionHistory = r.decisionHistory[:tx.decisionHistoryLen]
}

func (r *resolver) setInstall(key string, value *PkgAction) {
	for _, tx := range r.transactions {
		if _, logged := tx.install[key]; !logged {
			old, exists := r.toInstall[key]
			tx.install[key] = actionUndo{value: old, exists: exists}
		}
	}
	r.toInstall[key] = value
	if value != nil && value.Atom != nil {
		if r.installKeys == nil {
			r.installKeys = make(map[string][]string)
		}
		if cp := value.Atom.CP(); !slices.Contains(r.installKeys[cp], key) {
			r.installKeys[cp] = append(r.installKeys[cp], key)
		}
	}
	if len(r.dependencyPath) > 0 {
		r.addActionOwner(key, r.dependencyPath[len(r.dependencyPath)-1])
	}
}

func (r *resolver) deleteInstall(key string) {
	for _, tx := range r.transactions {
		if _, logged := tx.install[key]; !logged {
			old, exists := r.toInstall[key]
			tx.install[key] = actionUndo{value: old, exists: exists}
		}
	}
	delete(r.toInstall, key)
	r.setActionOwners(key, nil)
}

func (r *resolver) setActionOwners(key string, owners map[string]bool) {
	if r.actionOwners == nil {
		r.actionOwners = make(map[string]map[string]bool)
	}
	for _, tx := range r.transactions {
		if _, logged := tx.actionOwners[key]; !logged {
			old, exists := r.actionOwners[key]
			tx.actionOwners[key] = stringSetUndo{value: cloneBoolMap(old), exists: exists}
		}
	}
	if len(owners) == 0 {
		delete(r.actionOwners, key)
		return
	}
	r.actionOwners[key] = owners
}

func (r *resolver) addActionOwner(key, owner string) {
	owners := cloneBoolMap(r.actionOwners[key])
	owners[owner] = true
	r.owners.add(owner, key)
	r.setActionOwners(key, owners)
}

func (r *resolver) setUninstall(key string, value *PkgAction) {
	for _, tx := range r.transactions {
		if _, logged := tx.uninstall[key]; !logged {
			old, exists := r.toUninstall[key]
			tx.uninstall[key] = actionUndo{value: old, exists: exists}
		}
	}
	r.toUninstall[key] = value
}

func (r *resolver) setSeenDep(key string, value bool) {
	for _, tx := range r.transactions {
		if _, logged := tx.seenDeps[key]; !logged {
			old, exists := r.seenDeps[key]
			tx.seenDeps[key] = boolUndo{value: old, exists: exists}
		}
	}
	r.seenDeps[key] = value
}

func (r *resolver) setSelectedCP(key string) {
	for _, tx := range r.transactions {
		if _, logged := tx.selectedCPs[key]; !logged {
			old, exists := r.selectedCPs[key]
			tx.selectedCPs[key] = boolUndo{value: old, exists: exists}
		}
	}
	r.selectedCPs[key] = true
}

func (r *resolver) deleteSeenDep(key string) {
	for _, tx := range r.transactions {
		if _, logged := tx.seenDeps[key]; !logged {
			old, exists := r.seenDeps[key]
			tx.seenDeps[key] = boolUndo{value: old, exists: exists}
		}
	}
	delete(r.seenDeps, key)
}

func (r *resolver) setConstraints(key string, value []*atom.Atom) {
	for _, tx := range r.transactions {
		if _, logged := tx.constraints[key]; !logged {
			old, exists := r.constraints[key]
			tx.constraints[key] = constraintsUndo{value: append([]*atom.Atom(nil), old...), exists: exists}
		}
	}
	r.constraints[key] = value
}

func (r *resolver) setConstraintCauses(key string, value []ConflictRequirement) {
	for _, tx := range r.transactions {
		if _, logged := tx.constraintCauses[key]; !logged {
			old, exists := r.constraintCauses[key]
			tx.constraintCauses[key] = constraintCausesUndo{value: append([]ConflictRequirement(nil), old...), exists: exists}
		}
	}
	r.constraintCauses[key] = value
}

func (r *resolver) setUseOverride(key, flag string, value bool) {
	for _, tx := range r.transactions {
		if _, logged := tx.useOverrides[key]; !logged {
			old, exists := r.useOverrides[key]
			tx.useOverrides[key] = useOverrideUndo{value: cloneBoolMap(old), exists: exists}
		}
	}
	if r.useOverrides[key] == nil {
		r.useOverrides[key] = make(map[string]bool)
	}
	r.useOverrides[key][flag] = value
	r.useOverrideGeneration++
}

func (r *resolver) setUseChangeSeen(key string, value bool) {
	for _, tx := range r.transactions {
		if _, logged := tx.useChangeSeen[key]; !logged {
			old, exists := r.useChangeSeen[key]
			tx.useChangeSeen[key] = boolUndo{value: old, exists: exists}
		}
	}
	r.useChangeSeen[key] = value
}

func (r *resolver) expandTargets(targets []string) ([]*atom.Atom, error) {
	var atoms []*atom.Atom
	appendSet := func(set *WorldSet, label string) error {
		if set == nil {
			return nil
		}
		if set.LoadError != nil {
			return fmt.Errorf("load %s set: %w", label, set.LoadError)
		}
		for _, entry := range set.Entries {
			a, err := atom.ParsePackageAtom(entry)
			if err != nil {
				if r.config.KeepGoing {
					r.conflicts = append(r.conflicts, fmt.Sprintf("bad %s entry %q: %v", label, entry, err))
					continue
				}
				if label == "world" {
					return fmt.Errorf("resolve: could not parse world entry %q: %w. Inspect with arise maintain world --check", entry, err)
				}
				return fmt.Errorf("resolve: could not parse %s entry %q: %w", label, entry, err)
			}
			atoms = append(atoms, a)
			if label == "world" {
				if r.worldTargets == nil {
					r.worldTargets = make(map[string]bool)
				}
				r.worldTargets[a.CP()] = true
			}
		}
		return nil
	}

	for _, target := range targets {
		target = strings.TrimSpace(target)
		if target == "" {
			continue
		}

		// handle @world expansion
		if target == "@world" {
			// Portage's @world is the union of the selected profile's @system
			// set and the user world file.
			if err := appendSet(r.systemSet, "system"); err != nil {
				return nil, err
			}
			if err := appendSet(r.worldSet, "world"); err != nil {
				return nil, err
			}
			continue
		}
		if target == "@system" {
			if err := appendSet(r.systemSet, "system"); err != nil {
				return nil, err
			}
			continue
		}
		if strings.HasPrefix(target, "@") {
			if r.config.PackageSetExpander == nil {
				return nil, fmt.Errorf("resolve: package set %q is not available", target)
			}
			entries, err := r.config.PackageSetExpander(target)
			if err != nil {
				return nil, fmt.Errorf("resolve: expand package set %q: %w", target, err)
			}
			if target == "@preserved-rebuild" {
				r.config.Reinstall = true
				r.config.Oneshot = true
			}
			for _, entry := range entries {
				a, err := parseGeneratedSetAtom(entry)
				if err != nil {
					return nil, fmt.Errorf("resolve: could not parse %s entry %q: %w", target, entry, err)
				}
				atoms = append(atoms, a)
				switch target {
				case "@live-rebuild", "@module-rebuild", "@x11-module-rebuild", "@golang-rebuild", "@rust-rebuild", "@changed-deps":
					if r.rebuildTargets == nil {
						r.rebuildTargets = map[*atom.Atom]bool{}
					}
					r.rebuildTargets[a] = true
				}
				r.explicitTargets[a.CP()] = true
			}
			continue
		}

		// parse atom
		a, err := atom.ParsePackageAtom(target)
		if err != nil {
			if !strings.Contains(target, "/") {
				matches := r.graph.BarePackageCandidates(target)
				switch len(matches) {
				case 0:
					if name, nameErr := atom.ParsePackageAtom("virtual/" + target); nameErr == nil && name.Package == target {
						msg := fmt.Sprintf("package %q could not be found in the indexed repositories", target)
						if suggestions := r.packageSuggestions(target, 3); len(suggestions) != 0 {
							msg += "; maybe you meant: " + strings.Join(suggestions, ", ")
						} else {
							msg += "; check repository configuration and refresh with arise sync or arise index"
						}
						r.conflicts = append(r.conflicts, msg)
						if r.config.KeepGoing {
							continue
						}
						return nil, errors.New(msg)
					}
				case 1:
					a, err = atom.Parse(matches[0])
					if err != nil {
						if r.config.KeepGoing {
							r.conflicts = append(r.conflicts, fmt.Sprintf("bad target %q: %v", target, err))
							continue
						}
						return nil, fmt.Errorf("parse target %q: %w", target, err)
					}
					atoms = append(atoms, a)
					r.explicitTargets[a.CP()] = true
					r.directTargets[a.CP()] = true
					continue
				default:
					names := strings.Join(matches, ", ")
					msg := fmt.Sprintf("ambiguous package name %q matches %d packages: [%s]", target, len(matches), names)
					r.conflicts = append(r.conflicts, msg)
					if r.config.KeepGoing {
						continue
					}
					return nil, fmt.Errorf("resolve: %s", msg)
				}
			}
			if r.config.KeepGoing {
				r.conflicts = append(r.conflicts, fmt.Sprintf("bad target %q: %v", target, err))
				continue
			}
			return nil, fmt.Errorf("resolve: could not parse package specification %q: %w", target, err)
		}
		atoms = append(atoms, a)
		r.explicitTargets[a.CP()] = true
		r.directTargets[a.CP()] = true
	}

	return atoms, nil
}

// parseGeneratedSetAtom accepts ordinary package atoms and the bare installed
// CPVs returned by generated rebuild sets. A bare CPV is an installed package
// identity, so its set meaning is an exact-version constraint rather than the
// invalid versionless-operator syntax rejected for user-supplied atoms.
func parseGeneratedSetAtom(entry string) (*atom.Atom, error) {
	a, err := atom.ParsePackageAtom(entry)
	if err == nil {
		return a, nil
	}
	identity, identityErr := atom.Parse(entry)
	if identityErr != nil || identity.Version == nil || identity.Op != atom.OpNone {
		return nil, err
	}
	identity.Op = atom.OpEq
	return identity, nil
}

// BarePackageCandidates returns sorted category/package identities for a bare
// target. Like emerge, it prefers a single ordinary package over names shared
// with acct-group, acct-user, or virtual packages. Other collisions remain
// ambiguous; account packages are still resolved normally as dependencies.
func (g *DepGraph) BarePackageCandidates(name string) []string {
	var matches []string
	var ordinary string
	ordinaryCount := 0
	for cp := range g.Packages {
		category, packageName, ok := strings.Cut(cp, "/")
		if !ok || packageName != name {
			continue
		}
		matches = append(matches, cp)
		switch category {
		case "acct-group", "acct-user", "virtual":
		default:
			ordinary = cp
			ordinaryCount++
		}
	}
	if ordinaryCount == 1 {
		return []string{ordinary}
	}
	sort.Strings(matches)
	return matches
}

// refreshCommittedDirectUpdates closes the narrow gap where an optional child
// update is rolled back with a speculative alternative even though its exact
// installed parent version remains in the committed traversal. It is a single
// pass over transactional seenDeps, not a graph-wide or fixed-point rescan.
func (r *resolver) refreshCommittedDirectUpdates() error {
	type selectedVersion struct {
		node *PkgNode
		vi   *VersionInfo
	}
	versions := make(map[string]selectedVersion)
	for _, node := range r.graph.Packages {
		if node == nil || node.Atom == nil {
			continue
		}
		for _, vi := range node.Versions {
			if vi != nil {
				versions[dependencyVersionKey(node.Atom.CP(), vi.Version, vi.Slot, vi.Repository)] = selectedVersion{node: node, vi: vi}
			}
		}
	}
	keys := make([]string, 0, len(r.seenDeps))
	for key, seen := range r.seenDeps {
		if seen {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := r.checkContext(); err != nil {
			return err
		}
		entry := versions[key]
		if entry.vi == nil {
			continue
		}
		selected := entry.vi
		if selected.Installed {
			if replacement, _ := r.scheduledReplacement(entry.node, selected, DomainROOT); replacement != nil {
				selected = replacement
			}
		}
		edges, err := r.planningDependencies(entry.node, selected)
		if err != nil {
			return err
		}
		// Refresh is a second traversal of a committed parent version. Preserve
		// the same provenance context as processDeps so a --newuse dependency
		// action is owned by the replacement parent and cannot be retracted with
		// the superseded installed parent.
		owner := dependencyVersionKey(entry.node.Atom.CP(), selected.Version, selected.Slot, selected.Repository)
		r.dependencyPath = append(r.dependencyPath, owner)
		for _, edge := range edges {
			if len(edge.AnyOf) > 0 || edge.Block {
				continue
			}
			if err := r.processEdge(edge, 1); err != nil {
				r.dependencyPath = r.dependencyPath[:len(r.dependencyPath)-1]
				return err
			}
		}
		r.dependencyPath = r.dependencyPath[:len(r.dependencyPath)-1]
	}
	return nil
}

// refreshPlannedParentNewUseDependencies closes a provenance edge case in
// which replaying/replacing a parent retracts its already-selected dependency
// action after that dependency was marked seen. Scope this to direct
// dependencies of final planned parents; scanning every selected CP or every
// installed slot invents rebuilds outside Portage's transaction closure.
func (r *resolver) refreshPlannedParentNewUseDependencies() error {
	actions := mapToSlice(r.toInstall)
	for _, action := range actions {
		if action.Atom == nil {
			continue
		}
		node := r.graph.Packages[action.Atom.CP()]
		if node == nil {
			continue
		}
		parent := r.findMatchingVersion(node, action.Atom)
		if parent == nil {
			continue
		}
		edges, err := r.planningDependencies(node, parent)
		if err != nil {
			return err
		}
		owner := dependencyVersionKey(node.Atom.CP(), parent.Version, parent.Slot, parent.Repository)
		r.dependencyPath = append(r.dependencyPath, owner)
		for _, edge := range edges {
			if edge.Block || len(edge.AnyOf) > 0 || edge.DepAtom == nil {
				continue
			}
			flags := edge.UseFlags
			if flags == nil {
				flags = r.candidateUseFlags(node, parent)
			}
			if edge.UseCond != "" && !conditionsEnabled(flags, edge.UseCond) {
				continue
			}
			dep := resolveUseDependencies(edge.DepAtom, flags)
			depNode := r.graph.Packages[dep.CP()]
			installed := r.matchingInstalledVersionInDomain(depNode, dep, edge.Domain)
			if installed == nil {
				continue
			}
			candidate := r.findMatchingVersion(depNode, dep)
			if candidate == nil || !candidate.Available || r.packageVersionScheduled(depNode, candidate) ||
				!r.newUseChanged(depNode, installed, candidate, r.candidateUseFlags(depNode, candidate)) {
				continue
			}
			if err := r.planDependencyInDomain(versionedConstraintAtom(dep, candidate), dep, "--newuse dependency of "+node.Atom.CP(), 1, edge.Domain); err != nil {
				r.dependencyPath = r.dependencyPath[:len(r.dependencyPath)-1]
				return err
			}
		}
		r.dependencyPath = r.dependencyPath[:len(r.dependencyPath)-1]
	}
	return nil
}

func (r *resolver) decorateActionsForDisplay(actions []PkgAction) {
	if r.portageConfig == nil {
		return
	}
	for index := range actions {
		action := &actions[index]
		action.UseExpand = append([]string(nil), r.portageConfig.UseExpand...)
		action.UseExpandHidden = append([]string(nil), r.portageConfig.UseExpandHidden...)
		action.UseExpandImplicit = append([]string(nil), r.portageConfig.UseExpandImplicit...)
		action.ForcedUseFlags = make(map[string]bool)
		action.MaskedUseFlags = make(map[string]bool)
		if action.Atom == nil {
			continue
		}
		cpv := action.Atom.CP()
		if action.Atom.Version != nil {
			cpv += "-" + action.Atom.Version.Raw
		}
		stable := false
		slot := action.Slot
		if action.Subslot != "" {
			slot += "/" + action.Subslot
		}
		node := r.graph.Packages[action.Atom.CP()]
		if node != nil {
			for _, candidate := range node.Versions {
				if candidate == nil || candidate.Version == nil || action.Atom.Version == nil ||
					candidate.Version.Raw != action.Atom.Version.Raw || candidate.Slot != action.Slot ||
					(action.Subslot != "" && candidate.Subslot != action.Subslot) ||
					(action.Repository != "" && candidate.Repository != action.Repository) {
					continue
				}
				stable = r.versionStableKeyword(cpv, candidate)
				if len(r.useOverrides) != 0 && len(r.useOverrides[r.versionKey(node, candidate)]) != 0 {
					action.ConfiguredUseFlags = r.baseUseByVersion[candidate]
				}
				break
			}
		}
		for _, raw := range strings.Fields(action.IUse) {
			flag := strings.TrimLeft(raw, "+-")
			if flag == "" {
				continue
			}
			if r.portageConfig.UseMaskedFor(cpv, slot, action.Repository, flag, stable) {
				action.MaskedUseFlags[flag] = true
			} else if r.portageConfig.UseForcedFor(cpv, slot, action.Repository, flag, stable) {
				action.ForcedUseFlags[flag] = true
			}
		}
	}
}

func (r *resolver) resolveTargets(targetAtoms []*atom.Atom) error {
	for _, target := range targetAtoms {
		reason := "world target"
		if r.explicitTargets[target.CP()] {
			reason = "explicit target"
		}
		if err := r.planPackage(target, reason, 0); err != nil {
			return err
		}
	}
	return nil
}

// A valid installed fallback can hide the conflict that an exact preview
// would explain. Reuse the visible candidates already checked for the target.
func (r *resolver) warnSkippedRequiredUse(node *PkgNode, match candidateCacheEntry, depth int) {
	next, current := match.requiredUseRejected, match.version
	if depth != 0 || !r.config.Update || next == nil || !next.Available || current == nil || !current.Installed ||
		next.Slot != current.Slot || next.Version.Compare(current.Version) <= 0 {
		return
	}
	cpv := node.Atom.CP() + "-" + next.Version.Raw
	if next.Repository != "" {
		cpv += "::" + next.Repository
	}
	r.warnings = append(r.warnings, fmt.Sprintf("Skipped %s because its REQUIRED_USE check failed. Review with arise --pretend =%s", cpv, cpv))
}

func (r *resolver) planPackage(target *atom.Atom, reason string, depth int) error {
	if err := r.checkContext(); err != nil {
		return err
	}
	if depth > 100 {
		return fmt.Errorf("resolve: dependency chain is too deep for %s — there may be a circular dependency", target.CP())
	}

	cp := target.CP()

	node := r.graph.Packages[cp]
	resolvedFromProvider := false
	if node == nil {
		// Check for virtual providers
		if providers, ok := r.graph.ProvidersOf[cp]; ok {
			for _, providerCP := range providers {
				node = r.graph.Packages[providerCP]
				if node != nil {
					resolvedFromProvider = true
					break
				}
			}
		}
	}
	if node == nil {
		msg := fmt.Sprintf("package %s could not be found in the repository", cp)
		if suggestions := r.packageSuggestions(cp, 3); len(suggestions) != 0 {
			msg += "; maybe you meant: " + strings.Join(suggestions, ", ")
		}
		r.conflicts = append(r.conflicts, msg)
		if r.config.KeepGoing {
			return nil
		}
		return fmt.Errorf("%s", msg)
	}
	r.setSelectedCP(node.Atom.CP())

	// find best version matching the target constraint
	var vi *VersionInfo
	matchTarget := target
	if resolvedFromProvider {
		matchTarget = node.Atom
	}
	match := r.matchingCandidate(node, matchTarget)
	r.warnSkippedRequiredUse(node, match, depth)
	vi = match.version
	if vi == nil && match.requiredUseRejected != nil {
		rejected := match.requiredUseRejected
		msg := r.requiredUseConflict(cp, node, rejected, r.requiredUseError(node, rejected))
		r.conflicts = append(r.conflicts, msg)
		if r.config.KeepGoing {
			return nil
		}
		return fmt.Errorf("%s", msg)
	}
	if vi == nil {
		installed := matchingInstalledVersion(node, matchTarget)
		if installed != nil && versionAtomMatches(node.Atom, matchTarget, installed, installedFlags(installed)) {
			masked := r.matchingMaskStatuses(node, matchTarget)
			if len(masked) > 0 {
				r.warnings = append(r.warnings, fmt.Sprintf("installed package %s-%s is masked (%s)", cp, installed.Version.Raw, strings.Join(masked, "; ")))
				if r.config.Deep {
					return r.processDeps(node, installed, target.String(), depth+1, DomainROOT)
				}
				return nil
			}
			if !r.explicitTargets[cp] {
				r.warnRetainedInstalled(node, matchTarget, installed)
				if r.config.Deep {
					return r.processDeps(node, installed, target.String(), depth+1, DomainROOT)
				}
				return nil
			}
		}
		msg := fmt.Sprintf("no installable version of %s satisfies the version constraint %s (%s)", cp, target.String(), reason)
		if unknown := unsupportedCandidates(node, matchTarget); len(unknown) > 0 {
			msg = fmt.Sprintf("unsupported EAPI for %s (%s)", target.String(), strings.Join(unknown, ", "))
		} else if masked := r.matchingMaskStatuses(node, matchTarget); len(masked) > 0 && r.allMatchingVersionsMasked(node, matchTarget) {
			msg = fmt.Sprintf("package masked: all matching versions of %s are masked (%s)", cp, strings.Join(masked, "; "))
			if hint := r.packageUnmaskHint(node, matchTarget); hint != "" {
				msg += "\n" + hint
			}
		} else if hint := r.keywordAcceptanceHint(node, matchTarget); hint != "" {
			msg += "\n" + hint
		}
		r.conflicts = append(r.conflicts, msg)
		slots := make(map[string]bool)
		for _, candidate := range node.Versions {
			if candidate != nil {
				slots[candidate.Slot] = true
			}
		}
		var candidates []ConflictCandidate
		for slot := range slots {
			candidates = append(candidates, r.slotConflictCandidates(node, slot, []*atom.Atom{matchTarget})...)
		}
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].CPV != candidates[j].CPV {
				return candidates[i].CPV < candidates[j].CPV
			}
			return candidates[i].State < candidates[j].State
		})
		r.conflictDetails = append(r.conflictDetails, ConflictDetail{
			Kind: "no-installable-candidate", Package: cp, Message: msg,
			Requirements: []ConflictRequirement{{Atom: matchTarget.String(), Reason: reason}},
			Candidates:   candidates,
		})
		if r.config.KeepGoing {
			return nil
		}
		return fmt.Errorf("%s", msg)
	}
	if vi.Installed && !vi.Available {
		if !r.explicitTargets[cp] {
			r.warnRetainedInstalled(node, matchTarget, vi)
			if r.config.Deep {
				return r.processDeps(node, vi, target.String(), depth+1, DomainROOT)
			}
			return nil
		}
	}
	if !resolvedFromProvider {
		if r.constraints == nil {
			r.constraints = make(map[string][]*atom.Atom)
		}
		constraintKey := cp + "|" + vi.Slot
		existingVersion := ""
		for _, key := range r.installKeys[cp] {
			action := r.toInstall[key]
			if action != nil && action.Atom != nil && action.Slot == vi.Slot && action.Atom.Version != nil {
				existingVersion = action.Atom.Version.Raw
				break
			}
		}
		constraint := target
		if r.pendingConstraint != nil && r.pendingConstraint.CP() == cp {
			constraint = r.pendingConstraint
		}
		text := r.constraintString(constraint)
		// Hundreds of packages can repeat one requirement. Keep every cause
		// for diagnostics, but match each distinct requirement only once.
		if !slices.ContainsFunc(r.constraints[constraintKey], func(a *atom.Atom) bool { return r.constraintString(a) == text }) {
			r.setConstraints(constraintKey, append(r.constraints[constraintKey], constraint))
		}
		r.setConstraintCauses(constraintKey, append(r.constraintCauses[constraintKey], ConflictRequirement{
			Atom: text, Reason: r.pendingReason,
		}))
		versionChoices := r.versionsSatisfyingAll(node, vi.Slot, r.constraints[constraintKey])
		if len(versionChoices) > 0 {
			constrained := versionChoices[0]
			decisionKey := "version:" + cp + ":" + vi.Slot
			var replayVersions []*VersionInfo
			installedInSlot := node.GetInstalledVersionForSlot(vi.Slot)
			explicitNewerRoot := depth == 0 && r.explicitTargets[cp] && installedInSlot != nil &&
				vi.Version != nil && installedInSlot.Version != nil && vi.Version.Compare(installedInSlot.Version) > 0
			for _, candidate := range versionChoices {
				if candidate.Available {
					if explicitNewerRoot && candidate.Version != nil && installedInSlot.Version != nil &&
						candidate.Version.Compare(installedInSlot.Version) <= 0 && candidate.Slot == installedInSlot.Slot {
						continue
					}
					replayVersions = append(replayVersions, candidate)
				}
			}
			if forced, ok := r.choiceOverrides[decisionKey]; ok && forced >= 0 && forced < len(replayVersions) {
				constrained = replayVersions[forced]
			}
			if existingVersion != "" && constrained.Version != nil && existingVersion != constrained.Version.Raw {
				if err := r.consumeBacktrack("version", cp+":"+vi.Slot, existingVersion, constrained.Version.Raw); err != nil {
					msg := err.Error()
					r.conflicts = append(r.conflicts, msg)
					return fmt.Errorf("%s", msg)
				}
			}
			vi = constrained
			if len(replayVersions) > 1 && depth > 0 {
				chosen := 0
				labels := make(map[int]string, len(replayVersions))
				order := make([]int, len(replayVersions))
				for index, candidate := range replayVersions {
					order[index] = index
					labels[index] = cp + "-" + candidate.Version.Raw
					if candidate == constrained {
						chosen = index
					}
				}
				r.recordReplayChoice(replayDecision{subjects: []string{cp}, kind: "version", depKey: decisionKey, chosen: chosen, order: order, labels: labels})
			}
		} else {
			msg := fmt.Sprintf("slot conflict: no single version of %s:%s satisfies all accumulated constraints", cp, vi.Slot)
			r.conflicts = append(r.conflicts, msg)
			r.conflictDetails = append(r.conflictDetails, ConflictDetail{
				Kind: "slot-conflict", Package: cp, Slot: vi.Slot, Message: msg,
				Requirements: append([]ConflictRequirement(nil), r.constraintCauses[constraintKey]...),
				Candidates:   r.slotConflictCandidates(node, vi.Slot, r.constraints[constraintKey]),
			})
			if !r.config.KeepGoing {
				return fmt.Errorf("%s", msg)
			}
		}
	}

	if err := validateVersionMetadataEAPI(vi); err != nil {
		msg := fmt.Sprintf("invalid EAPI metadata for %s: %v", cp, err)
		r.conflicts = append(r.conflicts, msg)
		if r.config.KeepGoing {
			return nil
		}
		return fmt.Errorf("%s", msg)
	}

	// Check license
	licenseCheck := licenseKey{vi, r.useOverrideGeneration}
	if vi.License != "" && !r.licenseAccepted[licenseCheck] {
		cpv := cp
		if vi.Version != nil {
			cpv += "-" + vi.Version.Raw
		}
		acceptLicenses := r.portageConfig.AcceptedLicensesFor(cpv, policySlot(vi), vi.Repository)
		if !LicenseExpressionAccepted(vi.License, acceptLicenses, r.candidateUseFlags(node, vi)) {
			licenses := missingLicenseChoices(vi.License, acceptLicenses, r.candidateUseFlags(node, vi))
			required := vi.License
			if len(licenses) > 0 {
				required = strings.Join(licenses, " ")
			}
			msg := fmt.Sprintf("license %s not accepted for %s", required, cp)
			if len(licenses) > 0 {
				msg += "\n" + portageAppendHint("licenses", "package.license", cp, versionedCP(cp, vi), licenses)
			}
			r.conflicts = append(r.conflicts, msg)
			if r.config.KeepGoing {
				return nil
			}
			return fmt.Errorf("%s", msg)
		}
		if r.licenseAccepted == nil {
			r.licenseAccepted = make(map[licenseKey]bool)
		}
		r.licenseAccepted[licenseCheck] = true
	}

	// check if already installed and satisfies constraints
	var installed *VersionInfo
	if current := r.installedNode(cp, r.pendingDomain); current != nil {
		installed = current.GetInstalledVersionForSlot(vi.Slot)
	}
	environmentABIChanged := installed != nil &&
		installed.InstalledPhaseEnvABI != "" &&
		!portage.PhaseEnvironmentABICompatible(installed.InstalledPhaseEnvABI)
	installedConstraint := target
	// Internal dependency planning pins the chosen repository candidate to an
	// exact CPV while retaining the original, unpinned atom in pendingConstraint.
	// The pin selects a version; it must not erase USE/slot requirements when we
	// decide whether the installed instance can satisfy the dependency. This is
	// especially important when repository and VDB state share one VersionInfo.
	if r.pendingConstraint != nil && r.pendingConstraint.CP() == cp {
		installedConstraint = r.pendingConstraint
	}
	// Portage upgrades an explicitly named package even without --update.
	// --update controls set members and traversal into dependencies; it is not
	// required for `emerge category/package` to select a newer visible CPV.
	allowUpdate := (r.config.Update || (depth == 0 && r.explicitTargets[cp])) && (depth == 0 || r.config.Deep)
	requestedReinstall := depth == 0 && (r.rebuildTargets[target] || (r.config.Reinstall || r.config.Resume) && r.explicitTargets[cp])
	defaultExplicitReinstall := r.config.ExplicitReinstall && !r.config.Update && !r.config.NoReplace && depth == 0 && r.directTargets[cp]

	// check package.provided — treat as already installed
	if r.isPackageProvided(target) {
		if !r.config.Update && !requestedReinstall {
			if installed != nil && !r.config.NoDeps && r.config.Deep {
				return r.processDeps(node, installed, target.String(), depth+1, DomainROOT)
			}
			return nil
		}
	}
	forceReinstall := requestedReinstall || defaultExplicitReinstall

	if installed != nil {
		if versionAtomMatches(node.Atom, installedConstraint, installed, installedFlags(installed)) {
			if r.versionExcluded(node, vi) {
				if r.config.Deep {
					return r.processDeps(node, installed, target.String(), depth+1, DomainROOT)
				}
				return nil
			}
			// --noreplace: skip if exact same version already installed
			if r.config.NoReplace && vi != nil && installed.Version != nil && vi.Version != nil &&
				vi.Version.Compare(installed.Version) == 0 {
				if r.config.Deep {
					return r.processDeps(node, installed, target.String(), depth+1, DomainROOT)
				}
				return nil
			}

			// already installed and satisfies constraint: decide if we need to update
			needInstall := depth > 0 && r.repairReachedBinding(node, installed, r.pendingDomain)
			if allowUpdate && vi != nil && vi.Version != nil && installed.Version != nil && vi.Version.Compare(installed.Version) > 0 {
				needInstall = true
			}
			if r.config.NewUse && r.newUseChanged(node, installed, vi, r.candidateUseFlags(node, vi)) {
				needInstall = true
			}
			if r.config.ChangedUse && effectiveUseChanged(installedFlags(installed), r.candidateUseFlags(node, vi)) {
				needInstall = true
			}
			if r.config.ChangedDeps && depsChanged(installed, vi, r.effectiveBdepsMode() != "n") {
				needInstall = true
			}
			if environmentABIChanged {
				needInstall = true
			}

			if !needInstall && !forceReinstall {
				// A looser dependency may already have scheduled a newer candidate
				// in this slot. If a later intersected constraint is satisfied by the
				// installed version, retaining it must also cancel that incompatible
				// replacement; otherwise the verifier sees the stale update rather
				// than the state chosen here.
				actionDomain := r.pendingDomain
				if actionDomain == "" {
					actionDomain = DomainROOT
				}
				keepOwner := dependencyVersionKey(cp, installed.Version, installed.Slot, installed.Repository)
				r.retractSupersededParent(cp, installed.Slot, keepOwner)
				for _, key := range r.installKeys[cp] {
					planned := r.toInstall[key]
					if planned == nil || planned.Atom == nil || planned.Atom.CP() != cp || planned.Slot != installed.Slot || normalizedActionDomain(planned.Domain) != actionDomain {
						continue
					}
					if r.rootActionKeys[key] {
						continue
					}
					if planned.Atom.Version == nil {
						continue
					}
					candidate := node.GetVersionFromRepository(planned.Atom.Version.Raw, planned.Repository)
					if candidate == nil || !versionAtomMatches(node.Atom, installedConstraint, candidate, r.candidateUseFlags(node, candidate)) {
						r.deleteInstall(key)
					}
				}
				// satisfied as-is; process deps if deep
				if r.config.Deep {
					return r.processDeps(node, installed, target.String(), depth+1, DomainROOT)
				}
				return nil
			}
		}
	}

	action := mergeAction(vi.Version, installed)

	// Exactly one candidate may occupy a CP/slot in the final plan. A later,
	// tighter constraint replaces an earlier choice after intersection above.
	selection, mergeErr := r.selectMergeType(node, vi)
	if mergeErr != nil {
		r.conflicts = append(r.conflicts, mergeErr.Error())
		if !r.config.KeepGoing {
			return mergeErr
		}
	}
	// A forced source reinstall cannot use metadata from an installed VDB entry
	// as though it were a repository ebuild. Other update modes retain their
	// existing installed-state semantics here; their selected replacements are
	// normally repository candidates.
	if forceReinstall && selection.kind == "source" && !vi.Available {
		rebuildErr := fmt.Errorf("no source ebuild is available for %s", bestVersionAtom(node.Atom, vi))
		r.conflicts = append(r.conflicts, rebuildErr.Error())
		if !r.config.KeepGoing {
			return rebuildErr
		}
		return nil
	}
	actionDomain := r.pendingDomain
	if actionDomain == "" {
		actionDomain = DomainROOT
	}
	actionKey := domainActionKey(versionActionKey(cp, vi), actionDomain)
	r.retractSupersededParent(cp, vi.Slot, dependencyVersionKey(cp, vi.Version, vi.Slot, vi.Repository))
	for _, key := range r.installKeys[cp] {
		existingAction := r.toInstall[key]
		if existingAction != nil && existingAction.Slot == vi.Slot && key != actionKey && normalizedActionDomain(existingAction.Domain) == actionDomain {
			r.deleteInstall(key)
		}
	}
	if _, exists := r.toInstall[actionKey]; !exists {
		resolvedAtom := bestVersionAtom(node.Atom, vi)
		if resolvedAtom == nil {
			resolvedAtom = target
		}
		r.setInstall(actionKey, &PkgAction{
			Atom:                 resolvedAtom,
			Action:               action,
			Reason:               reason,
			Slot:                 vi.Slot,
			Subslot:              vi.Subslot,
			Repository:           vi.Repository,
			SourceMetadataSHA256: vi.sourceFingerprint(),
			RepositoryPath:       vi.RepositoryPath,
			EAPI:                 vi.EAPI,
			Properties:           vi.Properties,
			SrcURI:               vi.SrcURI,
			Restrict:             vi.Restrict,
			IUse:                 vi.IUse,
			UseFlags:             r.candidateUseFlags(node, vi),
			MergeType:            selection.kind, BinaryPath: selection.path, RemoteBinary: selection.remote,
			BinaryMetadataSHA256: selection.metadata, BinaryRuntime: selection.runtime,
			Domain: actionDomain,
		})
		if vi.EAPIDeprecated {
			warning := fmt.Sprintf("selected %s from %s uses deprecated EAPI %s", resolvedAtom, vi.Repository, vi.EAPI)
			seen := false
			for _, existing := range r.warnings {
				if existing == warning {
					seen = true
					break
				}
			}
			if !seen {
				r.warnings = append(r.warnings, warning)
			}
		}
	} else if len(r.dependencyPath) > 0 {
		r.addActionOwner(actionKey, r.dependencyPath[len(r.dependencyPath)-1])
	}
	if depth == 0 {
		r.rootActionKeys[actionKey] = true
	}

	// A newly selected package always needs its direct dependency graph.
	// --deep controls traversal through packages already satisfied by the
	// installed state; it must not be forced for an ordinary install.
	return r.processDeps(node, vi, target.String(), depth+1, DomainROOT)
}

func (r *resolver) packageSuggestions(requested string, limit int) []string {
	if r == nil || r.graph == nil || limit <= 0 {
		return nil
	}
	type candidate struct {
		cp                string
		packageDistance   int
		categoryDistance  int
		atomDistance      int
		exactPackageName  bool
		binaryAlternative bool
	}
	requested = strings.ToLower(strings.TrimSpace(requested))
	requestedCategory, requestedPackage, qualified := strings.Cut(requested, "/")
	if !qualified {
		requestedPackage, requestedCategory = requestedCategory, ""
	}
	if requestedPackage == "" {
		return nil
	}
	packageThreshold := len(requestedPackage) / 4
	if packageThreshold < 2 {
		packageThreshold = 2
	}
	categoryThreshold := len(requestedCategory) / 4
	if categoryThreshold < 2 {
		categoryThreshold = 2
	}
	exactPackageNames := 0
	nearbyExactPackageNames := 0
	if qualified {
		for cp := range r.graph.Packages {
			category, name, ok := strings.Cut(strings.ToLower(cp), "/")
			if !ok || name != requestedPackage {
				continue
			}
			exactPackageNames++
			if editDistance(requestedCategory, category) <= categoryThreshold {
				nearbyExactPackageNames++
			}
		}
	}
	var candidates []candidate
	for cp := range r.graph.Packages {
		lower := strings.ToLower(cp)
		category, name, ok := strings.Cut(lower, "/")
		if !ok {
			continue
		}
		packageDistance := editDistance(requestedPackage, name)
		binaryAlternative := name == requestedPackage+"-bin" || requestedPackage == name+"-bin"
		if packageDistance > packageThreshold && !binaryAlternative {
			continue
		}
		var categoryDistance, atomDistance int
		if qualified {
			categoryDistance = editDistance(requestedCategory, category)
			atomDistance = editDistance(requested, lower)
		}
		exactPackageName := packageDistance == 0
		// When an exact name exists in several categories, suppress remote
		// categories if nearby corrections exist. A unique exact match remains
		// useful regardless of how different its Gentoo category is.
		if exactPackageName && exactPackageNames > 1 && nearbyExactPackageNames > 0 && categoryDistance > categoryThreshold {
			continue
		}
		candidates = append(candidates, candidate{
			cp: cp, packageDistance: packageDistance,
			categoryDistance:  categoryDistance,
			atomDistance:      atomDistance,
			exactPackageName:  exactPackageName,
			binaryAlternative: binaryAlternative,
		})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].exactPackageName != candidates[j].exactPackageName {
			return candidates[i].exactPackageName
		}
		if candidates[i].binaryAlternative != candidates[j].binaryAlternative {
			return candidates[i].binaryAlternative
		}
		if candidates[i].packageDistance != candidates[j].packageDistance {
			return candidates[i].packageDistance < candidates[j].packageDistance
		}
		if candidates[i].categoryDistance != candidates[j].categoryDistance {
			return candidates[i].categoryDistance < candidates[j].categoryDistance
		}
		if candidates[i].atomDistance != candidates[j].atomDistance {
			return candidates[i].atomDistance < candidates[j].atomDistance
		}
		return candidates[i].cp < candidates[j].cp
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	result := make([]string, len(candidates))
	for index := range candidates {
		result[index] = candidates[index].cp
	}
	return result
}

func editDistance(left, right string) int {
	a, b := []rune(left), []rune(right)
	previous := make([]int, len(b)+1)
	current := make([]int, len(b)+1)
	for index := range previous {
		previous[index] = index
	}
	for i := 1; i <= len(a); i++ {
		current[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 0
			if a[i-1] != b[j-1] {
				cost = 1
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}
		previous, current = current, previous
	}
	return previous[len(b)]
}

func dependencyVersionKey(cp string, version *atom.Version, slot, repository string) string {
	key := cp
	if version != nil {
		key += "-" + version.Raw + ":" + slot + "::" + repository
	}
	return key
}

func policySlot(vi *VersionInfo) string {
	if vi == nil || vi.Subslot == "" {
		if vi == nil {
			return ""
		}
		return vi.Slot
	}
	return vi.Slot + "/" + vi.Subslot
}

func actionDependencyVersionKey(action *PkgAction) string {
	if action == nil || action.Atom == nil {
		return ""
	}
	return dependencyVersionKey(action.Atom.CP(), action.Atom.Version, action.Slot, action.Repository)
}

// A USE override can select a different license branch, so the result holds
// only for one generation of overrides.
type licenseKey struct {
	version    *VersionInfo
	generation uint64
}

// parentVersion identifies the package slot named by a dependency version key.
type parentVersion struct{ cp, slot string }

// ownerIndex narrows owner retraction to the affected package slot. Entries
// are never removed, so a rollback needs no undo record. Callers must check
// each candidate against actionOwners.
type ownerIndex struct {
	versions map[parentVersion][]string // package slot -> owner keys
	actions  map[string]map[string]bool // owner key -> action keys
}

func (x *ownerIndex) add(owner, action string) {
	if x.actions == nil {
		x.versions, x.actions = make(map[parentVersion][]string), make(map[string]map[string]bool)
	}
	owned := x.actions[owner]
	if owned == nil {
		owned = make(map[string]bool)
		x.actions[owner] = owned
		parent := splitDependencyVersionKey(owner)
		x.versions[parent] = append(x.versions[parent], owner)
	}
	owned[action] = true
}

func splitDependencyVersionKey(key string) parentVersion {
	cpv, rest, _ := strings.Cut(key, ":")
	slot, _, _ := strings.Cut(rest, "::")
	if parsed, err := atom.ParsePackageAtom("=" + cpv); err == nil {
		return parentVersion{parsed.CP(), slot}
	}
	return parentVersion{cpv, slot}
}

// retractSupersededParent removes provenance contributed by other versions of
// a selected package slot. Parallel slots and packages whose name merely
// extends this one keep their dependencies. Actions with another owner or a
// root target remain. Removing a newly orphaned action recursively retracts
// dependencies introduced solely by that action's version.
func (r *resolver) retractSupersededParent(cp, slot, keepOwner string) {
	var queue []string
	for _, owner := range r.owners.versions[parentVersion{cp, slot}] {
		if owner != keepOwner {
			queue = append(queue, owner)
		}
	}
	sort.Strings(queue)
	superseded := len(queue)
	for i := 0; i < len(queue); i++ {
		owner := queue[i]
		found := false
		for _, key := range slices.Sorted(maps.Keys(r.owners.actions[owner])) {
			owners := r.actionOwners[key]
			action := r.toInstall[key]
			if !owners[owner] || action == nil {
				continue
			}
			found = true
			updated := cloneBoolMap(owners)
			delete(updated, owner)
			r.setActionOwners(key, updated)
			if len(updated) == 0 && !r.rootActionKeys[key] {
				if orphan := actionDependencyVersionKey(action); orphan != "" {
					queue = append(queue, orphan)
				}
				r.deleteInstall(key)
			}
		}
		// The index can still name owners that a rollback already removed.
		if found || i >= superseded {
			r.deleteSeenDep(owner)
		}
	}
}

type mergeSelection struct {
	kind, path, metadata string
	remote               bool
	runtime              *binpkg.RuntimeDependencies
}

func (r *resolver) selectMergeType(node *PkgNode, version *VersionInfo) (mergeSelection, error) {
	if !r.config.UsePkg && !r.config.UsePkgOnly {
		return mergeSelection{kind: "source"}, nil
	}
	if node == nil || node.Atom == nil || version == nil || version.Version == nil {
		return mergeSelection{kind: "source"}, fmt.Errorf("binary package selection lacks a concrete candidate")
	}
	exact := "=" + node.Atom.CP() + "-" + version.Version.Raw
	chost, abi := "", ""
	if r.config.PortageConfig != nil {
		chost = r.config.PortageConfig.MakeConf["CHOST"]
		abi = r.config.PortageConfig.MakeConf["ABI"]
	}
	policy := binpkg.CompatibilityPolicy{
		EPrefix:                   r.config.EPrefix,
		RequireSupportedLifecycle: true, SignedHooks: r.config.SignedBinaryHooks,
		ExpectedRuntime: &binpkg.RuntimeDependencies{RDepend: version.Rdepend, PDepend: version.Pdepend, IDepend: version.Idepend},
		UseFlags:        r.candidateUseFlags(node, version), IUse: version.IUse,
		RespectUse: r.config.BinpkgRespectUse, CHOST: chost, ABI: abi,
		Repository: version.Repository, Slot: version.Slot, Subslot: version.Subslot,
	}
	policy.MatchBuiltRuntime = func(info *binpkg.BinPkgInfo, builtUse map[string]bool) bool {
		return version.DependencyMetadataKnown && matchesPortageRuntime(info, version.EAPI, *policy.ExpectedRuntime, policy.UseFlags, builtUse)
	}
	local, err := r.config.localBinaries(node.Atom.CP())
	var binary *binpkg.BinPkgInfo
	remote := false
	if err == nil {
		binary, err = binpkg.FindCompatibleCandidate(local, exact, policy)
		if binary == nil && len(r.config.RemoteBinpkgs) != 0 {
			var remoteErr error
			binary, remoteErr = binpkg.FindCompatibleCandidate(r.config.RemoteBinpkgs, exact, policy)
			remote = binary != nil
			if remote || err == nil {
				err = remoteErr
			}
		}
	}
	if err != nil && r.config.UsePkgOnly {
		return mergeSelection{}, fmt.Errorf("binary-only: inspect %s: %w", exact, err)
	}
	if binary != nil && (version.Slot == "" || binary.Slot == "" || binary.Slot == version.Slot) {
		selection := mergeSelection{kind: "binary", path: binary.Path, remote: remote, metadata: binary.SelectionSHA256()}
		if binary.RuntimeDeps != *policy.ExpectedRuntime {
			deps := binary.RuntimeDeps
			selection.runtime = &deps
		}
		return selection, nil
	}
	if r.config.UsePkgOnly {
		return mergeSelection{}, fmt.Errorf("binary-only: no usable binary package for %s", exact)
	}
	return mergeSelection{kind: "source"}, nil
}

func (r *resolver) processDeps(node *PkgNode, vi *VersionInfo, parent string, depth int, domain DependencyDomain) error {
	if r.activeDeps == nil {
		r.activeDeps = make(map[string]int)
	}
	// Dependency traversal describes the final overlaid state, not an
	// intermediate installed state. A parent may be reached through a second
	// path after its replacement was already scheduled; in that case expanding
	// the installed VDB metadata would retain dependencies which the replacement
	// no longer has.
	if vi != nil && vi.Installed {
		if replacement, _ := r.scheduledReplacement(node, vi, domain); replacement != nil && replacement != vi {
			vi = replacement
		}
	}
	depKey := node.Atom.CP()
	if vi != nil && vi.Version != nil {
		depKey += "-" + vi.Version.Raw + ":" + vi.Slot + "::" + vi.Repository
	}
	domain = r.effectiveDomain(domain)
	depKey = domainActionKey(depKey, domain)
	if _, active := r.activeDeps[depKey]; active {
		// Cycles are normal in a Portage dependency graph and are handled by
		// stopping expansion at the active node.  The traversal path is an
		// internal implementation detail, not an actionable user warning.
		// Materializing every path also makes verbose and JSON plans grow
		// quadratically for large world graphs.
		return nil
	}
	if r.seenDeps[depKey] {
		return nil
	}
	r.setSeenDep(depKey, true)
	r.activeDeps[depKey] = len(r.dependencyPath)
	r.dependencyPath = append(r.dependencyPath, depKey)
	defer func() {
		delete(r.activeDeps, depKey)
		r.dependencyPath = r.dependencyPath[:len(r.dependencyPath)-1]
	}()

	edges, err := r.planningDependencies(node, vi)
	if err != nil {
		return fmt.Errorf("parse dependencies for %s: %w", depKey, err)
	}
	for i, edge := range edges {
		// Runtime dependencies of an installed host tool belong to the
		// host. Edges are cached and can also be used for a target build.
		if domain != DomainROOT && (domain == DomainBROOT || edge.Domain != DomainBROOT) {
			local := *edge
			local.Domain = domain
			edge = &local
		}
		// handle any-of groups
		if len(edge.AnyOf) > 0 {
			if err := r.processAnyOf(node, edge, domainActionKey(fmt.Sprintf("%s->%d", node.Atom.CP(), i), domain), depth); err != nil {
				return err
			}
			continue
		}

		if err := r.processEdge(edge, depth); err != nil {
			return err
		}
	}

	return nil
}

// Prefer a single slot for simultaneous lower and upper bounds from one
// dependency field, e.g. GIMP's <gexiv2-0.15 and >=gexiv2-0.14:=. Either
// bound alone can select a different slot. Disjoint bounds and explicit slots
// remain independent. Verification always checks the original requirements.
func (r *resolver) planningDependencies(node *PkgNode, vi *VersionInfo) ([]*DepEdge, error) {
	edges, err := r.dependenciesForVersion(node, vi)
	if err != nil || len(edges) < 2 {
		return edges, err
	}
	type group struct {
		target *PkgNode
		kind   DepType
		domain DependencyDomain
	}
	groups := make(map[group][]int)
	for i, edge := range edges {
		a := edge.DepAtom
		if edge.To == nil || len(edge.To.Slots) < 2 || edge.Block || a == nil || a.Slot != "" || a.SlotOp == atom.SlotOpStar {
			continue
		}
		switch a.Op {
		case atom.OpLess, atom.OpLessEq, atom.OpGt, atom.OpGtEq:
			if edge.UseCond != "" && !conditionsEnabled(edge.UseFlags, edge.UseCond) {
				continue
			}
			key := group{edge.To, edge.Type, edge.Domain}
			groups[key] = append(groups[key], i)
		}
	}
	copied := false
	for key, indices := range groups {
		if len(indices) < 2 {
			continue
		}
		slot := r.commonBoundSlot(key.target, edges, indices)
		if slot == "" {
			continue
		}
		if !copied {
			edges = slices.Clone(edges)
			copied = true
		}
		for _, i := range indices {
			edge := *edges[i]
			a := *edge.DepAtom
			a.Slot = slot
			edge.DepAtom = &a
			edges[i] = &edge
		}
	}
	return edges, nil
}

func (r *resolver) commonBoundSlot(target *PkgNode, edges []*DepEdge, indices []int) string {
	var lower, upper bool
	var constraints []*atom.Atom
	for _, i := range indices {
		edge := edges[i]
		a := resolveUseDependencies(edge.DepAtom, edge.UseFlags)
		lower = lower || a.Op == atom.OpGt || a.Op == atom.OpGtEq
		upper = upper || a.Op == atom.OpLess || a.Op == atom.OpLessEq
		constraints = append(constraints, a)
	}
	if !lower || !upper {
		return ""
	}
	var best *VersionInfo
	for slot := range target.Slots {
		candidate := r.findVersionSatisfyingAll(target, slot, constraints)
		if candidate != nil && betterVersionCandidate(candidate, best) {
			best = candidate
		}
	}
	if best == nil {
		return ""
	}
	return best.Slot
}

// dependenciesForVersion constructs edges from the metadata belonging to the
// selected version. Package-level edges are only a compatibility fallback for
// synthetic/test graphs; using them for repository packages can accidentally
// resolve the dependencies of a different (often live) version.
func (r *resolver) dependenciesForVersion(node *PkgNode, vi *VersionInfo) ([]*DepEdge, error) {
	return r.dependenciesForVersionMetadata(node, vi, planDependencies)
}

type compiledField struct {
	deps []*DepAtom
	refs []string
}

// Cache syntax across attempts within one solve. Selection, flags, domains and
// dependency-class filtering can change after a transaction rollback.
func (r *resolver) parseDependencyField(raw, eapi string, node *PkgNode, typ DepType, origin depstring.DependencyOrigin) (compiledField, error) {
	key := dependencyField{raw, eapi, origin, typ == DepTypePost}
	if parsed, ok := r.parsedDependencies[key]; ok {
		return parsed, nil
	}
	root, refs, err := depstring.ParseDependencies(raw, eapi, origin, key.post)
	var parsed compiledField
	if origin == depstring.SourceDependencies {
		parsed.refs = refs
	}
	if err != nil {
		return compiledField{}, fmt.Errorf("%s dependency class %d: %w", node.Atom.CP(), typ, err)
	}
	parsed.deps, err = compileDependencies(root)
	if err != nil {
		return compiledField{}, err
	}
	if r.parsedDependencies == nil {
		r.parsedDependencies = make(map[dependencyField]compiledField)
	}
	r.parsedDependencies[key] = parsed
	return parsed, nil
}

func (r *resolver) checkArchiveField(node *PkgNode, vi *VersionInfo, raw string, typ DepType, flags map[string]bool) error {
	field, err := r.parseDependencyField(raw, vi.EAPI, node, typ, depstring.SourceDependencies)
	if err != nil {
		return err
	}
	if err := depstring.CheckDependencyFlags(field.refs, r.baseUseByVersion[vi], nil); err != nil {
		return err
	}
	// PMS 8.3.3 forbids := inside any-of and PDEPEND. Only direct
	// positive requirements in an enabled group can need a binding.
	domain := DomainBROOT
	if typ == DepTypeRuntime {
		domain = DomainSYSROOT
		if vi.EAPI == "7" && r.config.InstalledByDomain[DomainSYSROOT7] != nil {
			domain = DomainSYSROOT7
		}
	}
	for _, dep := range field.deps {
		if dep.Block || dep.Atom == nil || dep.Atom.SlotOp != atom.SlotOpEq || dep.UseCond != "" && !conditionsEnabled(flags, dep.UseCond) {
			continue
		}
		need := resolveUseDependencies(dep.Atom, flags)
		if matchingInstalledVersion(r.installedNode(need.CP(), domain), need) == nil {
			return fmt.Errorf("cannot bind %s: no matching build provider installed in %s", need, domain)
		}
	}
	return nil
}

type dependencyPurpose uint8

const (
	planDependencies dependencyPurpose = iota
	inspectInstalledBindings
	verifyRetainedPackage
)

func (r *resolver) dependenciesForVersionMetadata(node *PkgNode, vi *VersionInfo, purpose dependencyPurpose) ([]*DepEdge, error) {
	if vi == nil || (!vi.DependencyMetadataKnown && !vi.InstalledDepsKnown && vi.Depend == "" && vi.Rdepend == "" && vi.Bdepend == "" && vi.Idepend == "" && vi.Pdepend == "" &&
		vi.InstalledDepend == "" && vi.InstalledRdepend == "" && vi.InstalledBdepend == "" && vi.InstalledIdepend == "" && vi.InstalledPdepend == "") {
		return node.Deps, nil
	}
	chosenEAPI := vi.EAPI
	fields := vi.recipeDependencyFields()
	scheduledVersion := r.packageVersionScheduled(node, vi)
	scheduledMergeType, runtime := r.mergeTypeForVersion(node, vi)
	useInstalledMetadata := purpose == inspectInstalledBindings || vi.Installed && !scheduledVersion && (!r.config.DynamicDeps || !vi.Available)
	if useInstalledMetadata && vi.InstalledEAPI != "" {
		chosenEAPI = vi.InstalledEAPI
	}
	features := eapis.Lookup(chosenEAPI)
	if chosenEAPI != "" && !features.Known {
		return nil, fmt.Errorf("unsupported EAPI %q", chosenEAPI)
	}
	var flags map[string]bool
	if useInstalledMetadata {
		flags = installedFlags(vi)
		fields = vi.installedDependencyFields()
	} else {
		flags = r.candidateUseFlags(node, vi)
		if scheduledMergeType == "binary" && runtime != nil {
			fields[1], fields[3], fields[4] = runtime.RDepend, runtime.IDepend, runtime.PDepend
		}
		if scheduledMergeType != "binary" && features.Executable {
			if err := depstring.ValidateDeclarations(vi.IUse, vi.Keywords); err != nil {
				return nil, fmt.Errorf("%s: %w", node.Atom.CP(), err)
			}
			slot := vi.Slot
			if vi.Subslot != "" {
				slot += "/" + vi.Subslot
			}
			if slot != "" {
				if err := atom.ValidateSlot(slot); err != nil {
					return nil, fmt.Errorf("%s: %w", node.Atom.CP(), err)
				}
			}
			if err := depstring.ValidateMetadata(r.baseUseByVersion[vi], chosenEAPI, vi.License, vi.Restrict, vi.Properties, vi.SrcURI, vi.Homepage); err != nil {
				return nil, fmt.Errorf("%s: %w", node.Atom.CP(), err)
			}
		}
	}
	deps := []struct {
		raw string
		typ DepType
	}{
		{fields[0], DepTypeDepend}, {fields[1], DepTypeRuntime},
		{fields[2], DepTypeBuild}, {fields[3], DepTypeInstall},
		{fields[4], DepTypePost},
	}
	if features.Known {
		filtered := deps[:0]
		for _, dependency := range deps {
			// Metadata variables introduced by a later EAPI are not part of the
			// package's dependency contract. Portage ignores them rather than
			// interpreting or rejecting their contents.
			if features.IgnoresDependency(dependency.typ.fieldName()) {
				continue
			}
			filtered = append(filtered, dependency)
		}
		deps = filtered
	}
	// An archive can defer installing runtime dependencies, but it must
	// still publish valid metadata and record its build-time ABI.
	if r.config.BuildPkgOnly && scheduledVersion && !useInstalledMetadata && scheduledMergeType != "binary" && features.Executable {
		for _, d := range deps {
			if d.raw == "" || d.typ == DepTypeDepend || d.typ == DepTypeBuild {
				continue
			}
			if err := r.checkArchiveField(node, vi, d.raw, d.typ, flags); err != nil {
				return nil, fmt.Errorf("%s %s: %w", node.Atom.CP(), d.typ.fieldName(), err)
			}
		}
	}
	if r.config.BuildPkgOnly && !r.config.Deep && scheduledMergeType != "binary" {
		filtered := deps[:0]
		for _, dependency := range deps {
			if dependency.typ == DepTypeDepend || dependency.typ == DepTypeBuild {
				filtered = append(filtered, dependency)
			}
		}
		deps = filtered
	}
	if r.onlyDepsTargets[node.Atom.CP()] && r.config.OnlyDepsWithRdeps == "n" {
		filtered := deps[:0]
		for _, dependency := range deps {
			if dependency.typ == DepTypeRuntime || dependency.typ == DepTypePost ||
				(dependency.typ == DepTypeInstall && r.config.OnlyDepsWithIDeps != "y") {
				continue
			}
			filtered = append(filtered, dependency)
		}
		deps = filtered
	}
	rootDeps := strings.ToLower(r.config.RootDeps)
	if rootDeps == "rdeps" {
		// Before EAPI 7, DEPEND belongs to the build host. Portage's rdeps
		// mode deliberately omits it for an alternate ROOT. EAPI 7 split
		// host tools into BDEPEND, making DEPEND a target-root requirement.
		if features.Known && !features.BDepend {
			filtered := deps[:0]
			for _, dependency := range deps {
				if dependency.typ != DepTypeDepend {
					filtered = append(filtered, dependency)
				}
			}
			deps = filtered
		}
	} else if rootDeps == "true" {
		// Portage additionally treats build/install dependencies as RDEPEND
		// in this mode, satisfying them in ROOT as well as their native
		// BROOT/SYSROOT domain.
		original := append([]struct {
			raw string
			typ DepType
		}(nil), deps...)
		for _, dependency := range original {
			switch dependency.typ {
			case DepTypeDepend, DepTypeBuild, DepTypeInstall:
				deps = append(deps, struct {
					raw string
					typ DepType
				}{dependency.raw, DepTypeRuntime})
			}
		}
	}
	if vi.Installed && !scheduledVersion {
		bdepsMode := r.effectiveBdepsMode()
		// A held package will neither build nor leave in this transaction.
		// Its historical toolchain may differ from the proposed version's
		// and introduce unrelated installs. Honor an explicit --with-bdeps=y.
		held := r.config.heldSlots != nil && r.config.heldSlots[worldSlot{node.Atom.CP(), vi.Slot}]
		if held && r.config.WithBdeps == "auto" {
			bdepsMode = "n"
		}
		filtered := deps[:0]
		for _, dependency := range deps {
			switch dependency.typ {
			case DepTypeRuntime, DepTypePost:
				filtered = append(filtered, dependency)
			case DepTypeDepend, DepTypeBuild:
				if bdepsMode != "n" {
					filtered = append(filtered, dependency)
				}
			case DepTypeInstall:
				// A native deep update follows install tools independently of
				// --with-bdeps. They aren't retained runtime requirements, and
				// keeping a target package mustn't modify a separate build host.
				if purpose == planDependencies && r.config.Deep && r.config.Update &&
					!held && !r.config.Resume && r.effectiveDomain(DomainBROOT) == DomainROOT {
					filtered = append(filtered, dependency)
				}
			}
		}
		deps = filtered
	} else if scheduledMergeType == "binary" && r.effectiveBdepsMode() != "y" {
		filtered := deps[:0]
		for _, dependency := range deps {
			if dependency.typ != DepTypeDepend && dependency.typ != DepTypeBuild {
				filtered = append(filtered, dependency)
				continue
			}
			// The binary no longer needs these providers. Check the
			// recorded expressions before publishing them to the VDB.
			if features.Executable && dependency.raw != "" {
				if _, err := r.parseDependencyField(dependency.raw, chosenEAPI, node, dependency.typ, depstring.BinaryDependencies); err != nil {
					return nil, err
				}
			}
		}
		deps = filtered
	}
	origin := depstring.SourceDependencies
	if useInstalledMetadata {
		origin = depstring.InstalledDependencies
	} else if scheduledMergeType == "binary" {
		origin = depstring.BinaryDependencies
	}
	var edges []*DepEdge
	for _, d := range deps {
		if d.raw == "" {
			continue
		}
		// A retained package needs only runtime and post dependencies. Apply
		// this after ROOT dependency promotion and before parsing, so obsolete
		// build metadata in the VDB cannot reject an unrelated transaction.
		if purpose == verifyRetainedPackage && d.typ != DepTypeRuntime && d.typ != DepTypePost {
			continue
		}
		parsed, err := r.parseDependencyField(d.raw, chosenEAPI, node, d.typ, origin)
		if err != nil {
			return nil, err
		}
		if len(parsed.refs) != 0 && features.Executable {
			if err := depstring.CheckDependencyFlags(parsed.refs, r.baseUseByVersion[vi], nil); err != nil {
				return nil, fmt.Errorf("%s %s: %w", node.Atom.CP(), d.typ.fieldName(), err)
			}
		}
		domain := dependencyDomainForEAPI(d.typ, chosenEAPI)
		if domain == DomainSYSROOT && chosenEAPI == "7" && r.config.InstalledByDomain[DomainSYSROOT7] != nil {
			domain = DomainSYSROOT7
		}
		for _, dep := range parsed.deps {
			// No install hooks run for a retained package. Its install-time
			// blockers cannot justify removing another package.
			if d.typ == DepTypeInstall && vi.Installed && !scheduledVersion && dep.Block {
				continue
			}
			edge := &DepEdge{
				From: node, owner: vi, Type: d.typ, Domain: domain,
				EAPI: chosenEAPI, DepAtom: dep.Atom, UseCond: dep.UseCond,
				Block: dep.Block, StrongBlock: dep.StrongBlock, UseFlags: flags,
			}
			if len(dep.choices) != 0 {
				edge.AnyOfGroups = dep.choices
				edge.AnyOf = appendChoiceLeaves(nil, dep.choices, "")
			} else {
				edge.To = r.graph.Packages[dep.Atom.CP()]
			}
			edges = append(edges, edge)
		}
	}
	return edges, nil
}

func (r *resolver) effectiveBdepsMode() string {
	mode := r.config.WithBdeps
	if mode == "" && r.config.WithBdepsAuto {
		mode = "auto"
	}
	if mode == "auto" {
		if r.config.UsePkg || r.config.UsePkgOnly || r.config.GetBinPkg || r.config.GetBinPkgOnly {
			return "n"
		}
		return "y"
	}
	return mode
}

func validateVersionMetadataEAPI(version *VersionInfo) error {
	if version == nil || version.EAPI == "" {
		return nil
	}
	f := eapis.Lookup(version.EAPI)
	if !f.Known {
		return fmt.Errorf("unsupported EAPI %q", version.EAPI)
	}
	if !f.IUSEDefaults {
		for _, flag := range strings.Fields(version.IUse) {
			if strings.HasPrefix(flag, "+") || strings.HasPrefix(flag, "-") {
				return fmt.Errorf("IUSE defaults require EAPI 1 or newer")
			}
		}
	}
	if !f.RequiredUse && strings.TrimSpace(version.RequiredUse) != "" {
		return fmt.Errorf("REQUIRED_USE requires EAPI 4 or newer")
	}
	return nil
}

// A source package can use its installed predecessor during its own build,
// before that slot is replaced. The caller must match the installed atom
// (including USE) and confirm that the owner is the scheduled replacement.
func (r *resolver) buildsWithPrevious(edge *DepEdge, dep *atom.Atom, installed *VersionInfo) bool {
	return (edge.Type == DepTypeBuild || edge.Type == DepTypeDepend) &&
		edge.owner != nil && edge.From != nil && edge.From.Atom.CP() == dep.CP() &&
		installed != nil && installed.Slot == edge.owner.Slot &&
		dep.SlotOp != atom.SlotOpEq && r.effectiveDomain(edge.Domain) == DomainROOT
}

func (r *resolver) previousBuildInput(edge *DepEdge, dep *atom.Atom, removed map[string]bool) bool {
	if edge == nil || edge.owner == nil || edge.From == nil || dep == nil || edge.From.Atom.CP() != dep.CP() {
		return false
	}
	old := r.matchingInstalledVersionInDomain(edge.From, dep, edge.Domain)
	if !r.buildsWithPrevious(edge, dep, old) || removed[versionActionKey(dep.CP(), old)] {
		return false
	}
	replacement, ok := r.scheduledReplacement(edge.From, old, edge.Domain)
	return ok && replacement == edge.owner
}

func (r *resolver) processEdge(edge *DepEdge, depth int) error {
	if err := r.checkContext(); err != nil {
		return err
	}
	parentFlags := edge.UseFlags
	if parentFlags == nil {
		parentFlags = r.effectiveNodeUseFlags(edge.From)
	}
	if edge.UseCond != "" && !conditionsEnabled(parentFlags, edge.UseCond) {
		return nil
	}
	if edge.Type == DepTypeBuild && !r.packageScheduled(edge.From) && r.effectiveBdepsMode() == "n" {
		return nil
	}

	depAtom := resolveUseDependencies(edge.DepAtom, parentFlags)
	if edge.Block {
		resolved := *edge
		resolved.DepAtom = depAtom
		return r.processBlock(&resolved)
	}
	if depAtom == nil {
		return nil
	}
	r.recordDependencyOrigin(depAtom.CP(), edge.From.Atom.CP(), edge.UseCond)

	toNode := edge.To
	if toNode == nil {
		cp := depAtom.CP()
		toNode = r.dependencyNode(cp, edge.Domain)
	}
	if toNode == nil {
		if len(r.graph.ProvidersOf[depAtom.CP()]) > 0 {
			return r.processProviderDependency(edge.From, depAtom, depth, edge.Domain)
		}
	}
	if toNode == nil {
		// An exact CP lookup and the virtual provider map have both failed.
		// A matching SLOT on a different CP cannot satisfy this atom.
		msg := fmt.Sprintf("dependency %s required by %s could not be satisfied", depAtom.String(), edge.From.Atom.CP())
		return r.missingDependency(depAtom, edge.From.Atom.CP(), msg)
	}

	// check if installed version satisfies the dep
	installed := r.matchingInstalledVersionInDomain(toNode, depAtom, edge.Domain)
	if installed != nil {
		if replacement, replaces := r.scheduledReplacement(toNode, installed, edge.Domain); replaces {
			if versionAtomMatches(toNode.Atom, depAtom, replacement, r.candidateUseFlags(toNode, replacement)) {
				// A previously scheduled exact-slot replacement satisfies this
				// edge, but it must not freeze a later unqualified --deep --update
				// dependency at the old slot. LLVM's clang-common transition is a
				// real example: clang:21 schedules clang-runtime:21 before the new
				// clang-common adds an unqualified runtime dependency selecting 22.
				best := r.findMatchingVersion(toNode, depAtom)
				newer := r.config.Deep && r.config.Update && best != nil && best.Version != nil &&
					replacement.Version != nil && best.Version.Compare(replacement.Version) > 0
				if !newer {
					if r.config.Deep || edge.Type == DepTypeBuild {
						return r.processDeps(toNode, replacement, depAtom.String(), depth+1, edge.Domain)
					}
					return nil
				}
			} else if edge.owner == replacement && r.buildsWithPrevious(edge, depAtom, installed) {
				return nil
			}
			installed, depAtom = r.survivingProvider(toNode, depAtom, edge.Domain)
		}
	}
	if installed != nil {
		// A satisfied := edge binds to the provider used for the build.
		// On resume, probing a newer subslot here can turn an old worker
		// marker into an unsaved upgrade that the original plan held back.
		// Saved targets, unsatisfied constraints, stale bindings and explicit
		// deep updates are still processed independently.
		if !r.config.Resume && edge.DepAtom != nil && edge.DepAtom.SlotOp == atom.SlotOpEq {
			// Slot-operator rebuilds must use the same visibility, keyword, atom,
			// repository and USE-aware selector as ordinary dependency planning.
			// GetBestVersion includes raw masked/live records and can invent an
			// uninstallable rebuild target.
			best := r.findMatchingVersion(toNode, depAtom)
			if best != nil && atom.EffectiveSubslot(installed.Slot, installed.Subslot) != atom.EffectiveSubslot(best.Slot, best.Subslot) {
				if r.config.IgnoreBuiltSlotOperatorDeps == "y" {
					// Update dep without triggering dependent rebuilds
					reason := fmt.Sprintf("dependency of %s", edge.From.Atom.CP())
					return r.planDependencyInDomain(bestVersionAtom(toNode.Atom, best), depAtom, reason, depth, edge.Domain)
				}
				reason := fmt.Sprintf("slot operator rebuild of %s (dep of %s)", toNode.Atom.CP(), edge.From.Atom.CP())
				return r.planDependencyInDomain(bestVersionAtom(toNode.Atom, best), depAtom, reason, depth, edge.Domain)
			}
		}
		if r.repairReachedBinding(toNode, installed, edge.Domain) {
			// Rebuild in the installed slot. A newer compatible recipe may
			// be needed if the old one requires the previous provider ABI.
			constraint := *depAtom
			constraint.Slot = installed.Slot
			if candidate := r.findMatchingVersion(toNode, &constraint); candidate != nil && candidate.Available && candidate.Version.Compare(installed.Version) >= 0 {
				selected := versionedDependencyAtom(toNode, &constraint, candidate)
				return r.planDependencyInDomain(selected, &constraint, "stale slot binding required by "+edge.From.Atom.CP(), depth, edge.Domain)
			}
		}
		if r.config.Deep {
			// Deep traversal applies update and rebuild policy throughout the
			// selected closure, not only to explicit set members. In particular,
			// --newuse must rebuild an otherwise satisfied dependency when its
			// declared/effective USE state changed.
			best := r.findMatchingVersion(toNode, depAtom)
			if best != nil && best.Version != nil && installed.Version != nil {
				newer := r.config.Update && best.Version.Compare(installed.Version) > 0
				rebuild := r.config.NewUse && r.newUseChanged(toNode, installed, best, r.candidateUseFlags(toNode, best))
				rebuild = rebuild || (r.config.ChangedUse && effectiveUseChanged(installedFlags(installed), r.candidateUseFlags(toNode, best)))
				rebuild = rebuild || (r.config.ChangedDeps && depsChanged(installed, best, r.effectiveBdepsMode() != "n"))
				if newer || rebuild {
					reason := fmt.Sprintf("dependency of %s", edge.From.Atom.CP())
					return r.planDependencyInDomain(bestVersionAtom(toNode.Atom, best), depAtom, reason, depth, edge.Domain)
				}
			}
			return r.processDeps(toNode, installed, depAtom.String(), depth+1, edge.Domain)
		}
		return nil
	}

	// find best version that satisfies dep
	best := r.findMatchingVersion(toNode, depAtom)
	if best == nil {
		best = r.findMatchingVersionWithUseChanges(toNode, depAtom, edge.From.Atom.CP(), edge.UseCond)
	}

	if best == nil && len(r.graph.ProvidersOf[depAtom.CP()]) > 0 {
		return r.processProviderDependency(edge.From, depAtom, depth, edge.Domain)
	}

	if best == nil {
		msg := fmt.Sprintf("no installable version of %s satisfies constraint %s (required by %s)", toNode.Atom.CP(), depAtom.String(), edge.From.Atom.CP())
		if hint := r.keywordAcceptanceHint(toNode, depAtom); hint != "" {
			msg += "\n" + hint
		}
		return r.missingDependency(depAtom, edge.From.Atom.CP(), msg)
	}

	// install dependency
	reason := fmt.Sprintf("dependency of %s", edge.From.Atom.CP())
	bestAt := versionedDependencyAtom(toNode, depAtom, best)
	return r.planDependencyInDomain(bestAt, depAtom, reason, depth, edge.Domain)
}

func (r *resolver) missingDependency(dep *atom.Atom, parent, message string) error {
	r.conflicts = append(r.conflicts, message)
	r.conflictDetails = append(r.conflictDetails, ConflictDetail{
		Kind: "no-installable-candidate", Package: dep.CP(), Slot: dep.Slot, Message: message,
		Requirements: []ConflictRequirement{{Atom: dep.String(), Reason: "dependency of " + parent}},
	})
	if r.config.KeepGoing {
		return nil
	}
	return errors.New(message)
}

func (r *resolver) recordDependencyOrigin(child, parent, condition string) {
	if child == "" || parent == "" || child == parent {
		return
	}
	if r.dependencyProvenance == nil {
		r.dependencyProvenance = make(map[string][]dependencyOrigin)
	}
	origin := dependencyOrigin{parent: parent, condition: condition}
	for _, existing := range r.dependencyProvenance[child] {
		if existing == origin {
			return
		}
	}
	for _, tx := range r.transactions {
		if tx.originLengths == nil {
			tx.originLengths = make(map[string]int)
		}
		if _, exists := tx.originLengths[child]; !exists {
			tx.originLengths[child] = len(r.dependencyProvenance[child])
		}
	}
	r.dependencyProvenance[child] = append(r.dependencyProvenance[child], origin)
}

// A condition belongs to the parent that declares the edge. Only the
// final edge of this reverse walk is controlled by the direct target.
func (r *resolver) directTargetPath(requester string) (string, string, bool) {
	if r.directTargets[requester] {
		return requester, "", true
	}
	queue := []string{requester}
	seen := map[string]bool{requester: true}
	for len(queue) != 0 {
		current := queue[0]
		queue = queue[1:]
		for _, origin := range r.dependencyProvenance[current] {
			if seen[origin.parent] {
				continue
			}
			if r.directTargets[origin.parent] {
				return origin.parent, origin.condition, true
			}
			seen[origin.parent] = true
			queue = append(queue, origin.parent)
		}
	}
	return "", "", false
}

// The highest installed match is being replaced. Check the remaining
// slots before trying to put an incompatible version back into that slot.
func (r *resolver) survivingProvider(node *PkgNode, need *atom.Atom, domain DependencyDomain) (*VersionInfo, *atom.Atom) {
	cp := node.Atom.CP()
	installed := bestInstalledMatch(r.installedNode(cp, domain), need, func(v *VersionInfo) bool {
		_, replaced := r.scheduledReplacement(node, v, domain)
		return !replaced && r.toUninstall[versionActionKey(cp, v)] == nil
	})
	if installed == nil {
		return nil, need
	}
	// Continue to consider new slots during deep updates. Only narrow the
	// search if its best candidate conflicts with a scheduled replacement.
	best := r.findMatchingVersion(node, need)
	replacement, replaced := r.scheduledReplacement(node, best, domain)
	if !replaced || versionAtomMatches(node.Atom, need, replacement, r.candidateUseFlags(node, replacement)) {
		return installed, need
	}
	survivor := *need
	survivor.Slot = installed.Slot
	if survivor.SlotOp == atom.SlotOpStar {
		survivor.SlotOp = atom.SlotOpNone
	}
	return installed, &survivor
}

func (r *resolver) scheduledReplacement(node *PkgNode, installed *VersionInfo, domain DependencyDomain) (*VersionInfo, bool) {
	if node == nil || node.Atom == nil || installed == nil {
		return nil, false
	}
	// The action map already indexes every selected version by repository
	// and domain. Looking up this slot avoids scanning unrelated installs and
	// follows the transaction's undo log without a second mutable index.
	domain = r.effectiveDomain(domain)
	cp := node.Atom.CP()
	for _, vi := range node.Slots[installed.Slot] {
		if vi == nil || vi.Version == nil {
			continue
		}
		action := r.toInstall[domainActionKey(versionActionKey(cp, vi), domain)]
		if action != nil && action.Slot == installed.Slot && normalizedActionDomain(action.Domain) == domain {
			return vi, true
		}
	}
	if installed.Version != nil && len(node.Slots) > 1 {
		for _, candidate := range node.Versions {
			if candidate == nil || candidate.Version == nil || candidate.Slot == installed.Slot || candidate.Version.Raw != installed.Version.Raw {
				continue
			}
			action := r.toInstall[domainActionKey(versionActionKey(cp, candidate), domain)]
			if action != nil && action.Slot == candidate.Slot && normalizedActionDomain(action.Domain) == domain {
				return candidate, true
			}
		}
	}
	return nil, false
}

func (r *resolver) processProviderDependency(parent *PkgNode, depAtom *atom.Atom, depth int, domain DependencyDomain) error {
	type providerCandidate struct {
		idx        int
		node       *PkgNode
		constraint *atom.Atom
		installed  *VersionInfo
		best       *VersionInfo
	}
	var candidates []providerCandidate
	for _, providerCP := range r.graph.ProvidersOf[depAtom.CP()] {
		node := r.graph.Packages[providerCP]
		if node == nil {
			continue
		}
		constraint := providerConstraint(depAtom, node)
		installed := r.matchingInstalledVersionInDomain(node, constraint, domain)
		best := r.findMatchingVersion(node, constraint)
		if installed != nil || best != nil {
			candidates = append(candidates, providerCandidate{node: node, constraint: constraint, installed: installed, best: best})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if (candidates[i].installed != nil) != (candidates[j].installed != nil) {
			return candidates[i].installed != nil
		}
		return candidates[i].node.Atom.CP() < candidates[j].node.Atom.CP()
	})

	parentCP := "requested target"
	if parent != nil && parent.Atom != nil {
		parentCP = parent.Atom.CP()
	}
	if len(candidates) == 0 {
		msg := fmt.Sprintf("no provider of %s satisfies constraint %s (required by %s)", depAtom.CP(), depAtom, parentCP)
		r.conflicts = append(r.conflicts, msg)
		if r.config.KeepGoing {
			return nil
		}
		return fmt.Errorf("%s", msg)
	}
	decisionKey := "provider:" + parentCP + "->" + depAtom.CP()
	order := make([]int, len(candidates))
	labels := make(map[int]string, len(candidates))
	for index := range candidates {
		candidates[index].idx = index
		order[index] = index
		labels[index] = candidates[index].node.Atom.CP()
	}
	if forced, ok := r.choiceOverrides[decisionKey]; ok && forced >= 0 && forced < len(candidates) {
		candidates = candidates[forced:]
	}

	var failures []string
	var failureDetails []ConflictDetail
	for index, candidate := range candidates {
		tx := r.beginTransaction()
		var err error
		if candidate.installed != nil {
			if r.config.Deep {
				err = r.processDeps(candidate.node, candidate.installed, depAtom.String(), depth+1, domain)
			}
		} else {
			reason := fmt.Sprintf("provider of %s (dependency of %s)", depAtom.CP(), parentCP)
			selected := versionedConstraintAtom(candidate.constraint, candidate.best)
			err = r.planDependencyInDomain(selected, candidate.constraint, reason, depth, domain)
		}
		if err == nil && len(r.conflicts) == tx.conflictsLen {
			r.recordDependencyOrigin(candidate.node.Atom.CP(), parentCP, "")
			r.replayChoices = append(r.replayChoices, replayDecision{
				subjects: []string{candidate.node.Atom.CP()}, kind: "provider", depKey: decisionKey, chosen: candidate.idx,
				order: append([]int(nil), order...), labels: labels,
			})
			r.commitTransaction(tx)
			return nil
		}
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", candidate.node.Atom.CP(), err))
		} else {
			failures = append(failures, fmt.Sprintf("%s: %s", candidate.node.Atom.CP(), strings.Join(r.conflicts[tx.conflictsLen:], "; ")))
		}
		failureDetails = append(failureDetails, cloneConflictDetails(r.conflictDetails[tx.conflictDetailsLen:])...)
		r.rollbackTransaction(tx)
		if index+1 < len(candidates) {
			if err := r.consumeBacktrack("provider", decisionKey, candidate.node.Atom.CP(), candidates[index+1].node.Atom.CP()); err != nil {
				break
			}
		}
	}

	msg := fmt.Sprintf("no provider of %s produced a valid plan: %s", depAtom.CP(), strings.Join(failures, "; "))
	r.conflicts = append(r.conflicts, msg)
	r.conflictDetails = append(r.conflictDetails, failureDetails...)
	if r.config.KeepGoing {
		return nil
	}
	return fmt.Errorf("%s", msg)
}

func (r *resolver) packageScheduled(node *PkgNode) bool {
	if node == nil || node.Atom == nil {
		return false
	}
	cp := node.Atom.CP()
	for _, vi := range node.Versions {
		if vi != nil && vi.Version != nil {
			if action := r.toInstall[versionActionKey(cp, vi)]; action != nil {
				return true
			}
		}
	}
	if action := r.toInstall[cp]; action != nil {
		if action.Atom != nil && action.Atom.CP() == cp {
			return true
		}
	}
	return false
}

func (r *resolver) packageVersionScheduled(node *PkgNode, vi *VersionInfo) bool {
	for _, domain := range []DependencyDomain{DomainROOT, DomainSYSROOT, DomainSYSROOT7, DomainBROOT} {
		if r.packageVersionScheduledInDomain(node, vi, domain) {
			return true
		}
	}
	return false
}

func (r *resolver) packageVersionScheduledInDomain(node *PkgNode, vi *VersionInfo, domain DependencyDomain) bool {
	if node == nil || node.Atom == nil || vi == nil || vi.Version == nil {
		return false
	}
	action := r.toInstall[domainActionKey(versionActionKey(node.Atom.CP(), vi), domain)]
	return action != nil && action.Atom != nil && action.Atom.CP() == node.Atom.CP() &&
		(action.Slot == "" || action.Slot == vi.Slot)
}

func (r *resolver) mergeTypeForVersion(node *PkgNode, vi *VersionInfo) (string, *binpkg.RuntimeDependencies) {
	if node == nil || node.Atom == nil || vi == nil {
		return "", nil
	}
	action := r.toInstall[versionActionKey(node.Atom.CP(), vi)]
	if action == nil {
		return "", nil
	}
	return action.MergeType, action.BinaryRuntime
}

func (r *resolver) processAnyOf(node *PkgNode, edge *DepEdge, decisionKey string, depth int) error {
	if edge.UseCond != "" {
		flags := edge.UseFlags
		if flags == nil {
			flags = r.effectiveNodeUseFlags(node)
		}
		if !conditionsEnabled(flags, edge.UseCond) {
			return nil
		}
	}
	options := edgeAnyOfGroups(edge)
	type member struct {
		depAtom        *DepAtom
		installedVI    *VersionInfo
		best           *VersionInfo
		needsUseChange bool
	}
	// Try each conjunction alternative, preferring one whose every active
	// member is already installed.
	type candidate struct {
		idx               int
		members           []member
		installed         bool
		scheduled         bool
		providerInstalled bool
		pinConflict       bool
		blockerUpgrade    bool
	}
	var candidates []candidate
	activeOptions := 0

	for i, option := range options {
		optionFlags := edge.UseFlags
		if optionFlags == nil {
			optionFlags = r.effectiveNodeUseFlags(node)
		}
		candidate := candidate{idx: i, installed: true}
		feasible := true
		for _, opt := range option {
			if opt == nil || opt.Atom == nil && len(opt.choices) == 0 {
				continue
			}
			if opt.UseCond != "" && !conditionsEnabled(optionFlags, opt.UseCond) {
				continue
			}
			if len(opt.choices) > 0 {
				candidate.members = append(candidate.members, member{depAtom: opt})
				candidate.installed = false
				continue
			}
			resolvedOpt := *opt
			resolvedOpt.Atom = resolveUseDependencies(opt.Atom, optionFlags)
			if opt.Block {
				m := member{depAtom: &resolvedOpt}
				if !r.blockerMatched(&resolvedOpt, edge) {
					m.best = r.choiceBlockUpgrade(edge, &resolvedOpt)
					if m.best == nil {
						feasible = false
						break
					}
					candidate.installed = false
					candidate.blockerUpgrade = true
				}
				candidate.members = append(candidate.members, m)
				continue
			}
			toNode := r.dependencyNode(resolvedOpt.Atom.CP(), edge.Domain)
			if toNode == nil {
				feasible = false
				break
			}
			inst := r.matchingInstalledVersionInDomain(toNode, resolvedOpt.Atom, edge.Domain)
			best := r.findMatchingVersion(toNode, resolvedOpt.Atom)
			needsUseChange := false
			if inst == nil && best == nil {
				best, _ = r.matchingVersionUseChanges(toNode, resolvedOpt.Atom)
				needsUseChange = best != nil
			}
			if inst == nil && best == nil {
				feasible = false
				break
			}
			constraintVersion := best
			if constraintVersion == nil {
				constraintVersion = inst
			}
			if constraintVersion != nil && !r.previousBuildInput(edge, resolvedOpt.Atom, nil) {
				constraintKey := resolvedOpt.Atom.CP() + "|" + constraintVersion.Slot
				if existing := r.constraints[constraintKey]; len(existing) > 0 {
					combined := append(append([]*atom.Atom(nil), existing...), resolvedOpt.Atom)
					if len(r.versionsSatisfyingAll(toNode, constraintVersion.Slot, combined)) == 0 {
						feasible = false
						break
					}
				}
			}
			if edge.Domain == DomainROOT && inst == nil && r.conflictsWithWorldPin(toNode, best) {
				candidate.pinConflict = true
			}
			candidate.installed = candidate.installed && inst != nil
			// Version-pinned virtuals can require a new slot of an existing
			// provider. Keep that provider even before its upgrade is scheduled.
			providerAtom := &atom.Atom{Category: resolvedOpt.Atom.Category, Package: resolvedOpt.Atom.Package}
			candidate.providerInstalled = candidate.providerInstalled || matchingInstalledVersion(r.occupantNode(toNode.Atom.CP(), edge.Domain), providerAtom) != nil
			candidate.scheduled = candidate.scheduled || r.packageScheduled(toNode)
			candidate.members = append(candidate.members, member{depAtom: &resolvedOpt, installedVI: inst, best: best, needsUseChange: needsUseChange})
		}
		if feasible && len(candidate.members) == 0 {
			if matchesWithoutActiveLeaves(option, optionFlags) {
				return nil
			}
			continue
		}
		activeOptions++
		if feasible {
			candidates = append(candidates, candidate)
		}
	}

	if len(candidates) == 0 {
		if activeOptions == 0 && !anyOfRequiresActiveOption(edge.EAPI) {
			return nil
		}
		msg := fmt.Sprintf("none of the alternative dependencies required by %s could be satisfied: %s", node.Atom.CP(), choiceLabels(options))
		r.conflicts = append(r.conflicts, msg)
		if r.config.KeepGoing {
			return nil
		}
		return fmt.Errorf("%s", msg)
	}

	// Prefer a singleton alternative already selected elsewhere in the plan.
	// Otherwise retain the installed-first and declared-order rules below.
	sort.Slice(candidates, func(i, j int) bool {
		// Keep existing viable choices ahead of upgrades introduced solely
		// to clear a blocker.
		if candidates[i].blockerUpgrade != candidates[j].blockerUpgrade {
			return !candidates[i].blockerUpgrade
		}
		if candidates[i].pinConflict != candidates[j].pinConflict {
			return !candidates[i].pinConflict
		}
		singletons := len(candidates[i].members) == 1 && len(candidates[j].members) == 1
		if singletons && candidates[i].scheduled != candidates[j].scheduled {
			return candidates[i].scheduled
		}
		if singletons && candidates[i].installed != candidates[j].installed {
			installedCandidate := candidates[i]
			if !installedCandidate.installed {
				installedCandidate = candidates[j]
			}
			member := installedCandidate.members[0]
			staleInstalledAlternative := r.config.Deep && r.config.Update && r.anyOfInstalledAlternativeIsNotNewest(member.depAtom, member.installedVI)
			if !staleInstalledAlternative {
				return candidates[i].installed
			}
		}
		if singletons && !candidates[i].installed && !candidates[j].installed && candidates[i].providerInstalled != candidates[j].providerInstalled {
			return candidates[i].providerInstalled
		}
		// Multi-atom alternatives encode an implementation tuple. Eclasses order
		// these deliberately (for example newest configured Python first), so a
		// stale fully-installed tuple must not outrank the declared preference.
		return candidates[i].idx < candidates[j].idx
	})
	order := make([]int, 0, len(candidates))
	labels := make(map[int]string, len(candidates))
	for _, candidate := range candidates {
		order = append(order, candidate.idx)
		var atoms []string
		for _, member := range candidate.members {
			atoms = append(atoms, member.depAtom.choiceLabel())
		}
		labels[candidate.idx] = strings.Join(atoms, " + ")
	}
	if forced, ok := r.choiceOverrides[decisionKey]; ok {
		start := -1
		for index, candidate := range candidates {
			if candidate.idx == forced {
				start = index
				break
			}
		}
		if start >= 0 {
			candidates = candidates[start:]
		}
	}

	var failures []string
	var failureDetails []ConflictDetail
	for candidateIndex, chosen := range candidates {
		tx := r.beginTransaction()
		subjects := make([]string, 0, len(chosen.members))
		for _, member := range chosen.members {
			if len(member.depAtom.choices) > 0 {
				for _, leaf := range appendChoiceLeaves(nil, member.depAtom.choices, "") {
					subjects = append(subjects, leaf.Atom.CP())
				}
				continue
			}
			cp := member.depAtom.Atom.CP()
			subjects = append(subjects, cp)
			r.recordDependencyOrigin(cp, node.Atom.CP(), member.depAtom.UseCond)
		}
		r.replayChoices = append(r.replayChoices, replayDecision{
			subjects: subjects, kind: "any-of",
			depKey: decisionKey,
			chosen: chosen.idx,
			order:  append([]int(nil), order...),
			labels: labels,
		})

		var err error
		for index, chosenMember := range chosen.members {
			if chosenMember.depAtom.Block {
				if chosenMember.best != nil {
					err = r.planBlockUpgrade(edge, chosenMember.depAtom.Atom, chosenMember.best, depth)
					if err != nil {
						break
					}
				}
				continue
			}
			if len(chosenMember.depAtom.choices) > 0 {
				nested := *edge
				nested.UseCond = ""
				nested.AnyOfGroups = chosenMember.depAtom.choices
				key := fmt.Sprintf("%s/%d/%d", decisionKey, chosen.idx, index)
				if err = r.processAnyOf(node, &nested, key, depth); err != nil {
					break
				}
				continue
			}
			toNode := r.dependencyNode(chosenMember.depAtom.Atom.CP(), edge.Domain)
			if chosenMember.installedVI != nil {
				if r.previousBuildInput(edge, chosenMember.depAtom.Atom, nil) {
					continue
				}
				if r.config.Deep {
					best := chosenMember.best
					installed := chosenMember.installedVI
					if best != nil && best.Version != nil && installed.Version != nil {
						newer := r.config.Update && best.Version.Compare(installed.Version) > 0
						rebuild := r.config.NewUse && r.newUseChanged(toNode, installed, best, r.candidateUseFlags(toNode, best))
						rebuild = rebuild || (r.config.ChangedUse && effectiveUseChanged(installedFlags(installed), r.candidateUseFlags(toNode, best)))
						rebuild = rebuild || (r.config.ChangedDeps && depsChanged(installed, best, r.effectiveBdepsMode() != "n"))
						if newer || rebuild {
							reason := fmt.Sprintf("any-of dependency of %s", node.Atom.CP())
							err = r.planDependencyInDomain(versionedConstraintAtom(chosenMember.depAtom.Atom, best), chosenMember.depAtom.Atom, reason, depth, edge.Domain)
						} else {
							err = r.processDeps(toNode, installed, chosenMember.depAtom.Atom.String(), depth, edge.Domain)
						}
					} else {
						err = r.processDeps(toNode, installed, chosenMember.depAtom.Atom.String(), depth, edge.Domain)
					}
				}
			} else {
				if chosenMember.needsUseChange {
					chosenMember.best = r.findMatchingVersionWithUseChanges(toNode, chosenMember.depAtom.Atom, node.Atom.CP(), chosenMember.depAtom.UseCond)
				}
				if chosenMember.best == nil {
					err = fmt.Errorf("no installable version found for any-of dependency %s", chosenMember.depAtom.Atom.CP())
				} else {
					reason := fmt.Sprintf("any-of dependency of %s", node.Atom.CP())
					err = r.planDependencyInDomain(versionedConstraintAtom(chosenMember.depAtom.Atom, chosenMember.best), chosenMember.depAtom.Atom, reason, depth, edge.Domain)
				}
			}
			if err != nil {
				break
			}
		}

		// KeepGoing may turn a branch error into a recorded conflict. A branch
		// that added conflicts is still not a successful alternative.
		policyOnly := true
		for _, conflict := range r.conflicts[tx.conflictsLen:] {
			policyOnly = policyOnly && persistentRepairConflict(conflict)
		}
		if err == nil && policyOnly {
			r.commitTransaction(tx)
			return nil
		}
		if err != nil {
			failures = append(failures, fmt.Sprintf("alternative %d: %v", chosen.idx+1, err))
		} else {
			failures = append(failures, fmt.Sprintf("alternative %d: %s", chosen.idx+1, strings.Join(r.conflicts[tx.conflictsLen:], "; ")))
		}
		failureDetails = append(failureDetails, cloneConflictDetails(r.conflictDetails[tx.conflictDetailsLen:])...)
		r.rollbackTransaction(tx)

		if candidateIndex+1 < len(candidates) {
			if err := r.consumeBacktrack("any-of", decisionKey, fmt.Sprintf("alternative %d", chosen.idx+1), fmt.Sprintf("alternative %d", candidates[candidateIndex+1].idx+1)); err != nil {
				break
			}
		}
	}

	msg := fmt.Sprintf("none of the alternative dependencies required by %s produced a valid plan: %s", node.Atom.CP(), strings.Join(failures, "; "))
	r.conflicts = append(r.conflicts, msg)
	r.conflictDetails = append(r.conflictDetails, failureDetails...)
	if r.config.KeepGoing {
		return nil
	}
	return fmt.Errorf("%s", msg)
}

func (r *resolver) anyOfInstalledAlternativeIsNotNewest(depAtom *DepAtom, installed *VersionInfo) bool {
	if depAtom == nil || depAtom.Atom == nil || installed == nil || installed.Version == nil {
		return false
	}
	node := r.graph.Packages[depAtom.Atom.CP()]
	if node == nil {
		return false
	}
	for _, vi := range node.Versions {
		if vi != nil && vi.Installed && vi.Version != nil && vi.Version.Compare(installed.Version) > 0 {
			return true
		}
	}
	return false
}

func edgeAnyOfGroups(edge *DepEdge) [][]*DepAtom {
	if edge == nil {
		return nil
	}
	if len(edge.AnyOfGroups) > 0 {
		return edge.AnyOfGroups
	}
	groups := make([][]*DepAtom, 0, len(edge.AnyOf))
	for _, option := range edge.AnyOf {
		groups = append(groups, []*DepAtom{option})
	}
	return groups
}

func (r *resolver) planDependency(selected, constraint *atom.Atom, reason string, depth int) error {
	return r.planDependencyInDomain(selected, constraint, reason, depth, DomainROOT)
}

func (r *resolver) planDependencyInDomain(selected, constraint *atom.Atom, reason string, depth int, domain DependencyDomain) error {
	previous := r.pendingConstraint
	previousReason := r.pendingReason
	previousDomain := r.pendingDomain
	r.pendingConstraint = constraint
	r.pendingReason = reason
	r.pendingDomain = r.effectiveDomain(domain)
	err := r.planPackage(selected, reason, depth)
	r.pendingConstraint = previous
	r.pendingReason = previousReason
	r.pendingDomain = previousDomain
	return err
}

// A resume enumerates exact targets in checkpoint order. A later target
// can replace a weakly blocked version without --update. Only the pinned
// version in the installed slot can do so, even if newer recipes exist.
func (r *resolver) pinnedBlockerReplacement(node *PkgNode, installed *VersionInfo, blocker *atom.Atom) *atom.Atom {
	for _, target := range r.targetAtoms {
		if target.CP() != node.Atom.CP() || target.Op != atom.OpEq || target.Version == nil {
			continue
		}
		candidate := r.findMatchingVersion(node, target)
		if candidate == nil || !candidate.Available || candidate.Slot != installed.Slot || candidate.Version == nil || installed.Version == nil || candidate.Version.Compare(installed.Version) <= 0 {
			continue
		}
		if !versionAtomMatches(node.Atom, blocker, candidate, r.candidateUseFlags(node, candidate)) {
			return target
		}
	}
	return nil
}

func (r *resolver) blockedVersions(edge *DepEdge, toNode, installedNode *PkgNode) []*VersionInfo {
	except := r.weakBlockException(edge.DepAtom, edge.StrongBlock, edge)
	var blocked []*VersionInfo
	for _, installed := range installedNode.Versions {
		if installed == nil || !installed.Installed || sameBlockedVersion(installed, except) {
			continue
		}
		if replacement, replaces := r.scheduledReplacement(toNode, installed, edge.Domain); replaces && replacement != nil {
			if sameBlockedVersion(replacement, except) || edge.DepAtom == nil || !versionAtomMatches(toNode.Atom, edge.DepAtom, replacement, r.candidateUseFlags(toNode, replacement)) {
				continue
			}
		}
		if edge.DepAtom == nil || versionAtomMatches(installedNode.Atom, edge.DepAtom, installed, installedFlags(installed)) {
			blocked = append(blocked, installed)
		}
	}
	sort.Slice(blocked, func(i, j int) bool {
		if blocked[i].Slot != blocked[j].Slot {
			return blocked[i].Slot < blocked[j].Slot
		}
		return blocked[i].Version.Compare(blocked[j].Version) < 0
	})
	return blocked
}

func (r *resolver) processBlock(edge *DepEdge) error {
	toNode := edge.To
	if toNode == nil && edge.DepAtom != nil {
		toNode = r.dependencyNode(edge.DepAtom.CP(), edge.Domain)
	}
	if toNode == nil {
		return nil // nothing to block
	}
	installedNode := toNode
	blockDomain := r.effectiveDomain(edge.Domain)
	if graph := r.config.InstalledByDomain[blockDomain]; graph != nil {
		installedNode = graph.Packages[toNode.Atom.CP()]
		if installedNode == nil {
			return nil
		}
	}

	blocked := r.blockedVersions(edge, toNode, installedNode)
	if len(blocked) == 0 {
		return nil
	}
	if r.config.Resume && !edge.StrongBlock && blockDomain == DomainROOT && edge.DepAtom != nil && len(blocked) == 1 {
		if target := r.pinnedBlockerReplacement(toNode, blocked[0], edge.DepAtom); target != nil {
			return r.planPackage(target, "explicit target", 0)
		}
	}
	if blockDomain == DomainROOT && r.worldSet != nil && r.worldSet.LoadError != nil {
		return fmt.Errorf("cannot clear blocker %s: load world set: %w", edge.DepAtom, r.worldSet.LoadError)
	}
	if next := r.blockUpgrade(toNode, edge.DepAtom, blocked, blockDomain); next != nil {
		return r.planBlockUpgrade(edge, edge.DepAtom, next, 0)
	}

	cp := toNode.Atom.CP()

	// Never choose an explicit removal for a selected instance.
	isWorldPkg := false
	if blockDomain == DomainROOT {
		for _, old := range blocked {
			if len(r.blockSelections(installedNode, old, blockDomain)) != 0 {
				isWorldPkg = true
				break
			}
		}
		for _, t := range r.targetAtoms {
			if t.CP() == cp {
				isWorldPkg = true
				break
			}
		}
		// check if it's in our install list
		for _, a := range r.toInstall {
			if a.Atom != nil && a.Atom.CP() == cp {
				isWorldPkg = true
				break
			}
		}
	}

	blocker := edge.From.Atom.CP()

	if isWorldPkg {
		msg := fmt.Sprintf("%s (%s) prevents %s from being installed, but %s is selected by world, the system set or the transaction", blocker, edge.DepAtom.String(), cp, cp)
		r.conflicts = append(r.conflicts, msg)
		if r.config.KeepGoing {
			return nil
		}
		return fmt.Errorf("%s", msg)
	}

	// Uninstall every installed instance matched by the blocker atom. Parallel
	// slots not matched by a version/slot-qualified blocker remain in the final
	// state and may continue satisfying other dependencies.
	for _, installed := range blocked {
		if r.versionExcluded(installedNode, installed) {
			message := fmt.Sprintf("%s is blocked by %s, but its removal is excluded by --exclude", bestVersionAtom(installedNode.Atom, installed), blocker)
			r.conflicts = append(r.conflicts, message)
			if r.config.KeepGoing {
				return nil
			}
			return fmt.Errorf("%s", message)
		}
		cpv := cp
		if installed.Version != nil && installed.Version.Raw != "" {
			cpv = cp + "-" + versionRepositoryKey(installed.Version.Raw, installed.Repository)
		}
		key := domainActionKey(cpv, blockDomain)
		if existing, exists := r.toUninstall[key]; exists {
			if !slices.Contains(existing.RemovalBefore, blocker) {
				updated := *existing
				updated.RemovalBefore = append(append([]string(nil), existing.RemovalBefore...), blocker)
				sort.Strings(updated.RemovalBefore)
				r.setUninstall(key, &updated)
			}
		} else {
			strength := "weak"
			if edge.StrongBlock {
				strength = "strong; remove before merge"
			}
			r.setUninstall(key, &PkgAction{
				Atom:   bestVersionAtom(installedNode.Atom, installed),
				Action: "uninstall",
				Reason: fmt.Sprintf("%s blocker from %s", strength, blocker),
				Slot:   installed.Slot, Subslot: installed.Subslot, Repository: installed.Repository,
				Domain:        blockDomain,
				RemovalBefore: []string{blocker},
			})
		}
	}

	return nil
}

func (r *resolver) processCompleteGraph() {
	// scan all packages being installed and rebuild reverse deps
	// whose subslot operators trigger a rebuild

	ignoreSlotOps := r.config.IgnoreBuiltSlotOperatorDeps == "y"
	if !ignoreSlotOps && r.config.CompleteGraph {
		// A provider may have been committed by an earlier transaction while a
		// consumer rebuild was interrupted or deferred.  In that state there is
		// no provider action for the loop below to inspect, but the installed
		// consumer metadata still records the old := binding explicitly as
		// slot/subslot=.  Portage reports these as rR actions on the next plan.
		// Repair stale runtime bindings across the graph. Historical build
		// tools only trigger repairs for requested consumers. Provider changes
		// in this transaction still check all reverse bindings below.
		for _, binding := range r.staleInstalledSlotOperatorDependents() {
			dependent, installed := binding.node, binding.installed
			if _, scheduled := r.scheduledReplacement(dependent, installed, DomainROOT); scheduled {
				continue
			}
			if r.toUninstall[versionActionKey(dependent.Atom.CP(), installed)] != nil {
				continue // removed consumers do not need their stale ABI binding repaired
			}
			constraint := *dependent.Atom
			constraint.Slot = installed.Slot
			constraint.Subslot = ""
			candidate := r.findMatchingVersion(dependent, &constraint)
			if candidate == nil || !candidate.Available || r.versionExcluded(dependent, candidate) {
				continue
			}
			rebuild := staleSlotRepairAction(dependent, installed, candidate, r.candidateUseFlags(dependent, candidate))
			r.scheduleSlotRebuild(dependent, candidate, rebuild)
		}
	}

	processed := make(map[string]bool)

	for {
		if r.checkContext() != nil {
			return
		}
		r.metrics.CompleteGraphPasses++
		found := false
		installKeys := make([]string, 0, len(r.toInstall))
		for key := range r.toInstall {
			installKeys = append(installKeys, key)
		}
		sort.Strings(installKeys)
		for _, key := range installKeys {
			if r.checkContext() != nil {
				return
			}
			a := r.toInstall[key]
			cp := a.Atom.CP()
			if processed[key] || normalizedActionDomain(a.Domain) != DomainROOT {
				continue
			}
			processed[key] = true

			node := r.graph.Packages[cp]
			if node == nil {
				continue
			}

			newVI := r.findMatchingVersion(node, a.Atom)
			if newVI == nil {
				continue
			}
			installed := node.GetInstalledVersionForSlot(newVI.Slot)
			if installed == nil {
				continue
			}
			if atom.EffectiveSubslot(installed.Slot, installed.Subslot) == atom.EffectiveSubslot(newVI.Slot, newVI.Subslot) {
				continue
			}

			// subslot changed — rebuild all reverse deps with slot operators
			if ignoreSlotOps {
				continue
			}

			for _, binding := range r.installedSlotOperatorDependents(cp, installed.Slot) {
				dependent, installedDependent := binding.node, binding.installed
				if r.toUninstall[versionActionKey(dependent.Atom.CP(), installedDependent)] != nil {
					continue // a blocker removal must not be undone by an ABI rebuild
				}
				if _, scheduled := r.scheduledReplacement(dependent, installedDependent, DomainROOT); scheduled {
					continue // already being rebuilt
				}
				reason := fmt.Sprintf("slot operator rebuild (subslot change in %s)", cp)
				constraint := *dependent.Atom
				constraint.Slot = installedDependent.Slot
				constraint.Subslot = ""
				dVI := r.findMatchingVersion(dependent, &constraint)
				if dVI == nil || !dVI.Available || r.versionExcluded(dependent, dVI) {
					continue
				}
				rebuild := staleSlotRepairAction(dependent, installedDependent, dVI, r.candidateUseFlags(dependent, dVI))
				rebuild.Reason, rebuild.RebuildAfterCP = reason, cp
				if r.scheduleSlotRebuild(dependent, dVI, rebuild) {
					found = true
				}
			}
		}
		if !found {
			break
		}
	}
}

func (r *resolver) scheduleSlotRebuild(node *PkgNode, candidate *VersionInfo, action *PkgAction) bool {
	// A runtime-compatible archive of the same version can still carry the
	// old build-time binding. Recompile it against the selected provider.
	if action.Action == "reinstall" {
		if r.config.UsePkgOnly {
			r.conflicts = append(r.conflicts, fmt.Sprintf("binary-only: cannot verify rebuilt subslot binding for %s", action.Atom.CPV()))
			return false
		}
	} else {
		if err := r.selectRepairMerge(node, candidate, action); err != nil {
			r.conflicts = append(r.conflicts, err.Error())
			return false
		}
	}
	r.setInstall(versionActionKey(node.Atom.CP(), candidate), action)
	return true
}

func (r *resolver) selectRepairMerge(node *PkgNode, candidate *VersionInfo, action *PkgAction) error {
	selection, err := r.selectMergeType(node, candidate)
	if err != nil {
		return err
	}
	action.MergeType, action.BinaryPath = selection.kind, selection.path
	action.RemoteBinary, action.BinaryMetadataSHA256 = selection.remote, selection.metadata
	action.BinaryRuntime = selection.runtime
	return nil
}

func (v *VersionInfo) sourceFingerprint() string {
	if v == nil || !v.Available || !v.DependencyMetadataKnown || v.RepositoryPath == "" || v.EAPI == "" {
		return ""
	}
	slot := v.Slot
	if v.Subslot != "" {
		slot += "/" + v.Subslot
	}
	return metadata.SourceFingerprint(map[string]string{
		"EAPI": v.EAPI, "SLOT": slot, "IUSE": v.IUse, "REQUIRED_USE": v.RequiredUse, "KEYWORDS": v.Keywords, "LICENSE": v.License,
		"RESTRICT": v.Restrict, "PROPERTIES": v.Properties, "SRC_URI": v.SrcURI,
		"BDEPEND": v.Bdepend, "DEPEND": v.Depend, "RDEPEND": v.Rdepend, "PDEPEND": v.Pdepend, "IDEPEND": v.Idepend,
	})
}

func staleSlotRepairAction(dependent *PkgNode, installed, candidate *VersionInfo, useFlags map[string]bool) *PkgAction {
	action := "reinstall"
	if candidate.Version != nil && installed.Version != nil &&
		candidate.Version.Compare(installed.Version) != 0 {
		action = "update"
	}
	return &PkgAction{
		Atom: bestVersionAtom(dependent.Atom, candidate), Action: action, MergeType: "source",
		Reason: "slot operator rebuild (stale installed subslot binding)",
		Slot:   candidate.Slot, Subslot: candidate.Subslot, Repository: candidate.Repository,
		SourceMetadataSHA256: candidate.sourceFingerprint(),
		RepositoryPath:       candidate.RepositoryPath, SrcURI: candidate.SrcURI, Restrict: candidate.Restrict, EAPI: candidate.EAPI, Properties: candidate.Properties,
		InstalledVersion: installed.Version.Raw, InstalledSlot: installed.Slot,
		InstalledSubslot: installed.Subslot, InstalledRepository: installed.Repository,
		IUse: candidate.IUse, UseFlags: useFlags,
	}
}

// staleInstalledSlotOperatorDependents finds installed consumers whose VDB
// dependency metadata contains a built := atom naming a subslot that no
// installed provider currently has. Repository metadata normally contains an
// unexpanded := atom; the explicit subslot is the durable ABI binding written
// to VDB at merge time.
func (r *resolver) staleInstalledSlotOperatorDependents() []installedSlotOperatorDependent {
	var result []installedSlotOperatorDependent
	for _, dependent := range r.graph.Packages {
		if dependent == nil || !dependent.Installed {
			continue
		}
		for _, installed := range dependent.Versions {
			if installed == nil || !installed.Installed {
				continue
			}
			if r.setScoped && !r.selectedCPs[dependent.Atom.CP()] &&
				!r.seenDeps[dependencyVersionKey(dependent.Atom.CP(), installed.Version, installed.Slot, installed.Repository)] {
				continue
			}
			if r.installedVersionHasStaleBinding(dependent, installed) {
				result = append(result, installedSlotOperatorDependent{node: dependent, installed: installed, cp: dependent.Atom.CP()})
			}
		}
	}
	sortInstalledSlotOperatorDependents(result)
	return result
}

func (r *resolver) requestedInstalledConsumer(node *PkgNode, installed *VersionInfo) bool {
	for _, target := range r.targetAtoms {
		if target.CP() == node.Atom.CP() && matchingInstalledVersion(node, target) == installed {
			return true
		}
	}
	return false
}

func (r *resolver) installedVersionHasStaleBinding(dependent *PkgNode, installed *VersionInfo) bool {
	// Only concrete slot/subslot= atoms can be stale. Avoid parsing the
	// dependency tree for every unrelated installed package.
	if installed.DependencyMetadataKnown && !installedDependenciesContain(installed, "=") {
		return false
	}
	edges, err := r.dependenciesForInstalledVersion(dependent, installed)
	if err != nil {
		return false
	}
	flags := installedFlags(installed)
	for _, edge := range edges {
		if edge.Block {
			continue
		}
		if edge.UseCond != "" && !conditionsEnabled(flags, edge.UseCond) {
			continue
		}
		atoms := []*atom.Atom{edge.DepAtom}
		for _, member := range edge.AnyOf {
			if !member.Block && (member.UseCond == "" || conditionsEnabled(flags, member.UseCond)) {
				atoms = append(atoms, member.Atom)
			}
		}
		for _, dep := range atoms {
			if dep == nil || dep.SlotOp != atom.SlotOpEq || dep.Subslot == "" {
				continue
			}
			provider := r.graph.Packages[dep.CP()]
			if provider == nil {
				continue
			}
			for _, version := range provider.Versions {
				if version == nil || !version.Installed || dep.Slot != "" && version.Slot != dep.Slot {
					continue
				}
				if atom.EffectiveSubslot(version.Slot, version.Subslot) != dep.Subslot &&
					(edge.Type == DepTypeRuntime || edge.Type == DepTypePost || r.requestedInstalledConsumer(dependent, installed)) {
					return true
				}
				break
			}
		}
	}
	return false
}

// installedSlotOperatorDependents derives reverse := edges from the installed
// version metadata. PkgNode.RevDeps is repository-oriented and can describe a
// newly selected CPV rather than the installed instance whose ABI binding
// Portage recorded; relying on it misses real complete-graph rebuilds when the
// dependency metadata changed between those versions.
type installedSlotOperatorDependent struct {
	node      *PkgNode
	installed *VersionInfo
	cp        string
}

// Cache only the literal prefilter. An installed package scheduled for
// replacement can have different build dependencies on the next attempt.
func (r *resolver) installedBindingCandidates(providerCP string) []installedSlotOperatorDependent {
	if candidates, ok := r.bindingCandidates[providerCP]; ok {
		return candidates
	}
	var candidates []installedSlotOperatorDependent
	for _, dependent := range r.graph.Packages {
		if dependent == nil || !dependent.Installed {
			continue
		}
		for _, installed := range dependent.Versions {
			if installed == nil || !installed.Installed {
				continue
			}
			// A recorded binding must spell the provider CP literally. Skip
			// unrelated fields before constructing any edges, but keep synthetic
			// graphs that supply only prebuilt edges.
			if installed.DependencyMetadataKnown && !installedDependenciesContain(installed, providerCP) {
				continue
			}
			candidates = append(candidates, installedSlotOperatorDependent{node: dependent, installed: installed, cp: dependent.Atom.CP()})
		}
	}
	if r.bindingCandidates != nil {
		r.bindingCandidates[providerCP] = candidates
	}
	return candidates
}

func (r *resolver) installedSlotOperatorDependents(providerCP, providerSlot string) []installedSlotOperatorDependent {
	var result []installedSlotOperatorDependent
	for _, candidate := range r.installedBindingCandidates(providerCP) {
		dependent, installed := candidate.node, candidate.installed
		edges, err := r.dependenciesForInstalledVersion(dependent, installed)
		if err != nil {
			continue
		}
		flags := installedFlags(installed)
		matched := false
		for _, edge := range edges {
			if edge.UseCond != "" && !conditionsEnabled(flags, edge.UseCond) {
				continue
			}
			atoms := []*atom.Atom{edge.DepAtom}
			for _, member := range edge.AnyOf {
				if !member.Block && (member.UseCond == "" || conditionsEnabled(flags, member.UseCond)) {
					atoms = append(atoms, member.Atom)
				}
			}
			for _, dep := range atoms {
				if dep != nil && dep.CP() == providerCP && dep.SlotOp == atom.SlotOpEq && dep.Subslot != "" && (dep.Slot == "" || dep.Slot == providerSlot) {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if matched {
			result = append(result, candidate)
		}
	}
	sortInstalledSlotOperatorDependents(result)
	return result
}

func (vi *VersionInfo) recipeDependencyFields() [5]string {
	return [5]string{vi.Depend, vi.Rdepend, vi.Bdepend, vi.Idepend, vi.Pdepend}
}

// An authoritative VDB record can have no dependencies even when the
// current recipe of the same version adds new ones. Only legacy graphs
// without separate installed metadata need the recipe fallback.
func (vi *VersionInfo) installedDependencyFields() [5]string {
	fields := [5]string{vi.InstalledDepend, vi.InstalledRdepend, vi.InstalledBdepend, vi.InstalledIdepend, vi.InstalledPdepend}
	if !vi.InstalledDepsKnown && fields == [5]string{} {
		return vi.recipeDependencyFields()
	}
	return fields
}

func installedDependenciesContain(vi *VersionInfo, text string) bool {
	for _, raw := range vi.installedDependencyFields() {
		if strings.Contains(raw, text) {
			return true
		}
	}
	return false
}

func sortInstalledSlotOperatorDependents(result []installedSlotOperatorDependent) {
	sort.Slice(result, func(i, j int) bool {
		left, right := result[i], result[j]
		if left.cp != right.cp {
			return left.cp < right.cp
		}
		return left.installed.Slot < right.installed.Slot
	})
}

// dependenciesForInstalledVersion always selects the dependency strings saved
// in VDB. Dynamic-deps is appropriate for ordinary dependency traversal, but
// built slot-operator bindings exist only in the installed metadata.
func (r *resolver) dependenciesForInstalledVersion(node *PkgNode, installed *VersionInfo) ([]*DepEdge, error) {
	if installed == nil {
		return nil, nil
	}
	return r.dependenciesForVersionMetadata(node, installed, inspectInstalledBindings)
}

func (r *resolver) verifyPlannedState() {
	// Conflicts produced by the primary solve are authoritative. During a
	// repair pass, however, only user-policy requirements may be promoted into
	// this set; other newly produced conflicts belong to that intermediate plan.
	persistent := append([]string(nil), r.conflicts...)
	persistentSeen := make(map[string]bool, len(persistent))
	baseDetailsLen := len(r.conflictDetails)
	for _, conflict := range persistent {
		persistentSeen[conflict] = true
	}
	for attempt := 0; attempt < 100; attempt++ {
		if r.checkContext() != nil {
			return
		}
		r.metrics.VerifierPasses++
		r.conflicts = append(r.conflicts[:0], persistent...)
		r.conflictDetails = r.conflictDetails[:baseDetailsLen]
		before := r.verificationTransactionStateKey()
		r.verificationSubjects = nil
		repaired, repairs := r.verifyPlannedStatePass()
		if !repaired {
			return
		}
		if r.verificationTransactionStateKey() == before {
			message := "post-solve verification: complete-graph repair made no transaction progress"
			if len(repairs) > 0 {
				message += ": " + strings.Join(repairs, "; ")
			}
			r.conflicts = append(r.conflicts, message)
			r.conflictDetails = append(r.conflictDetails, ConflictDetail{Kind: "post-solve-verification", Message: message})
			return
		}
		r.metrics.VerifierRepairs++
		// Verification findings describe the current intermediate plan and are
		// recomputed after a repair. Policy changes discovered while resolving
		// that repair (USE, masks, licenses, etc.) remain requirements of every
		// later plan and must not be truncated with transient verifier output.
		for _, conflict := range r.conflicts[len(persistent):] {
			if !persistentRepairConflict(conflict) || persistentSeen[conflict] {
				continue
			}
			persistentSeen[conflict] = true
			persistent = append(persistent, conflict)
		}
	}
	r.conflicts = append(persistent, "post-solve verification: complete-graph repair did not converge")
	r.conflictDetails = append(r.conflictDetails[:baseDetailsLen], ConflictDetail{Kind: "post-solve-verification", Message: "post-solve verification: complete-graph repair did not converge"})
}

// Only requirements that need user policy changes survive verification repair
// passes. Solver and verifier conflicts describe an intermediate candidate and
// must be recomputed after the repair changes that candidate.
func persistentRepairConflict(conflict string) bool {
	return strings.HasPrefix(conflict, "USE changes are necessary to proceed:") ||
		strings.HasPrefix(conflict, "package masked:") ||
		strings.HasPrefix(conflict, "license ")
}

// A slot move removes an entire installed instance. An unsatisfied
// consumer of that slot cannot be dismissed as an unrelated orphan just
// because its ebuild has disappeared from the repository.
func (r *resolver) displacedSlot(edge *DepEdge, flags map[string]bool) bool {
	moved := func(a *atom.Atom) bool {
		if a == nil || a.Slot == "" {
			return false
		}
		node := r.dependencyNode(a.CP(), edge.Domain)
		old := r.matchingInstalledVersionInDomain(node, resolveUseDependencies(a, flags), edge.Domain)
		if old == nil {
			return false
		}
		next, ok := r.scheduledReplacement(node, old, edge.Domain)
		return ok && next.Slot != old.Slot
	}
	if !edge.Block && moved(edge.DepAtom) {
		return true
	}
	for _, member := range edge.AnyOf {
		if member != nil && moved(member.Atom) {
			return true
		}
	}
	return false
}

func (r *resolver) verifyPlannedStatePass() (bool, []string) {
	changed := make(map[string]bool)
	removed := make(map[string]bool)
	removedNames := make(map[string]bool)
	for _, action := range r.toInstall {
		if action.Atom != nil {
			changed[action.Atom.CP()] = true
		}
	}
	for _, action := range r.toUninstall {
		if action.Atom != nil {
			removed[actionVersionKey(action)] = true
			removedNames[action.Atom.CP()] = true
		}
	}
	affectedNames := make(map[string]bool, len(changed)+len(removedNames))
	for cp := range changed {
		affectedNames[cp] = true
		if provided := r.graph.Providers[cp]; provided != "" {
			affectedNames[provided] = true
		}
	}
	for cp := range removedNames {
		affectedNames[cp] = true
		if provided := r.graph.Providers[cp]; provided != "" {
			affectedNames[provided] = true
		}
	}
	seen := make(map[string]bool)
	repairAdded := false
	var repairs []string
	addConflictKey := func(key, message string) bool {
		if !seen[key] {
			seen[key] = true
			r.conflicts = append(r.conflicts, message)
			return true
		}
		return false
	}
	addConflict := func(message string) {
		if addConflictKey(message, message) {
			r.conflictDetails = append(r.conflictDetails, ConflictDetail{Kind: "post-solve-verification", Message: message})
		}
	}
	addIssue := func(node *PkgNode, vi *VersionInfo, parentChanging, displaced bool, message string) {
		if !r.exactTransaction && r.config.CompleteGraph && !parentChanging {
			added, err := r.scheduleVerificationRebuild(node, vi, message)
			if err != nil {
				addConflict(fmt.Sprintf("%s; repair failed: %v", message, err))
				return
			}
			if added {
				repairs = append(repairs, fmt.Sprintf("rebuild %s because %s", node.Atom.CP(), strings.TrimPrefix(message, "post-solve verification: ")))
				repairAdded = true
				return
			}
		}
		if !displaced && !r.exactTransaction && !parentChanging && node != nil && node.Atom != nil && node.GetBestVersion() == nil {
			cp := node.Atom.CP()
			diagnostic := fmt.Sprintf("installed-only package %s has no available ebuild and cannot retain a valid dependency graph (%s)", cp, strings.TrimPrefix(message, "post-solve verification: "))
			depKey := cp
			if vi != nil && vi.Version != nil {
				depKey += "-" + vi.Version.Raw + ":" + vi.Slot + "::" + vi.Repository
			}
			if !r.seenDeps[depKey] {
				// An orphan outside the selected world/system dependency closure is
				// depclean information, not a reason to block an unrelated update.
				warningPrefix := "installed-only package " + cp + " "
				found := false
				for _, warning := range r.warnings {
					found = found || strings.HasPrefix(warning, warningPrefix)
				}
				if !found {
					r.warnings = append(r.warnings, diagnostic+"; it is a depclean candidate")
				}
				return
			}
			detail := r.installedOnlyConflict(cp, vi, diagnostic)
			if addConflictKey("installed-only:"+cp, detail.Message) {
				r.conflictDetails = append(r.conflictDetails, detail)
			}
			return
		}
		if addConflictKey(message, message) {
			packageName := ""
			if node != nil && node.Atom != nil {
				packageName = node.Atom.CP()
			}
			r.conflictDetails = append(r.conflictDetails, ConflictDetail{Kind: "post-solve-verification", Package: packageName, Message: message})
		}
	}
	repairDependency := func(dep *atom.Atom, parentCP string, domain DependencyDomain) bool {
		// A repair is valid only when the caller will receive the changed
		// plan. In particular, PDEPEND has no phase-order check to catch a
		// missing action after a verifier has silently added it.
		if r.exactTransaction || r.config.EmptyTree || dep == nil {
			return false
		}
		node := r.graph.Packages[dep.CP()]
		best := r.findMatchingVersion(node, dep)
		if best == nil {
			best = r.findMatchingVersionWithUseChanges(node, dep, "", "")
		}
		if best == nil {
			return false
		}
		before := r.verificationRepairStateKey()
		selected := versionedDependencyAtom(node, dep, best)
		reason := "verification dependency repair required by " + parentCP
		if err := r.planDependencyInDomain(selected, dep, reason, 1, domain); err != nil {
			addConflict(fmt.Sprintf("post-solve verification: repair %s required by %s failed: %v", dep.String(), parentCP, err))
			return false
		}
		if r.verificationRepairStateKey() == before {
			// Planning can succeed without changing the transaction when another
			// selected parent immediately constrains the dependency back to the
			// existing candidate.  Treat that as an unresolved issue, not as a
			// repair, or verification loops until its hard pass limit and loses the
			// useful parent/atom diagnostic.
			return false
		}
		repairs = append(repairs, fmt.Sprintf("select %s for %s required by %s", best.Version.Raw, dep.CP(), parentCP))
		repairAdded = true
		return true
	}

	// Repository-only packages outside the transaction cannot affect the final
	// installed state. Excluding them here is important: a typical Gentoo tree
	// has tens of thousands of CPs, while the installed set is usually around a
	// thousand, and complete-graph repair may run several verification passes.
	packageCPs := make([]string, 0, len(r.toInstall)+len(r.graph.Packages)/32)
	packageScan := 0
	for cp, node := range r.graph.Packages {
		packageScan++
		if packageScan%256 == 0 && r.checkContext() != nil {
			return false, repairs
		}
		if !changed[cp] && (node == nil || !node.Installed) {
			continue
		}
		packageCPs = append(packageCPs, cp)
	}
	sort.Strings(packageCPs)
	names := indexTransactionNames(changed)
	for _, cp := range packageCPs {
		if r.checkContext() != nil {
			return false, repairs
		}
		node := r.graph.Packages[cp]
		if r.worldScoped && r.config.CompleteGraph && !changed[cp] && !r.selectedCPs[cp] && node != nil && node.GetBestVersion() != nil {
			// Portage completes the selected @world graph, not every
			// installed package on the machine. Available-but-unselected orphans
			// are depclean territory and must not be rebuilt into the transaction.
			continue
		}
		versions := r.finalVersions(node, removed)
		if len(versions) == 0 {
			continue
		}
		for _, vi := range versions {
			if r.checkContext() != nil {
				return false, repairs
			}
			parentChanging := r.packageVersionScheduled(node, vi)
			versionKey := dependencyVersionKey(cp, vi.Version, vi.Slot, vi.Repository)
			if r.worldScoped && r.config.CompleteGraph && !parentChanging {
				if !r.seenDeps[versionKey] {
					// Selection is version/slot-specific. Updating one Python, LLVM,
					// Ruby, or similar slot must not pull unrelated installed slots
					// into complete-graph repair merely because they share a CP.
					continue
				}
			}
			if !parentChanging && !versionDependenciesMentionTransaction(vi, names, r.toUninstall) {
				continue
			}
			purpose := planDependencies
			if !parentChanging {
				purpose = verifyRetainedPackage
			}
			edges, err := r.dependenciesForVersionMetadata(node, vi, purpose)
			if err != nil {
				addConflict(fmt.Sprintf("post-solve verification: parse dependencies for %s: %v", cp, err))
				continue
			}
			for _, edge := range edges {
				if r.checkContext() != nil {
					return false, repairs
				}
				// Build/install-time dependencies of retained packages need not remain
				// installed. They are mandatory for packages in this transaction.
				if !parentChanging && (edge.Type == DepTypeBuild || edge.Type == DepTypeDepend || edge.Type == DepTypeInstall) {
					continue
				}
				flags := edge.UseFlags
				if flags == nil {
					if parentChanging {
						flags = r.candidateUseFlags(node, vi)
					} else {
						flags = installedFlags(vi)
					}
				}
				if edge.UseCond != "" && !conditionsEnabled(flags, edge.UseCond) {
					continue
				}
				if len(edge.AnyOf) > 0 {
					if !r.finalChoiceSatisfied(edgeAnyOfGroups(edge), flags, removed, edge) && (parentChanging || r.anyOptionChanged(edge.AnyOf, affectedNames)) {
						for _, member := range edge.AnyOf {
							if member != nil && member.Atom != nil {
								r.verificationSubjects = append(r.verificationSubjects, member.Atom.CP())
							}
						}
						addIssue(node, vi, parentChanging, r.displacedSlot(edge, flags), fmt.Sprintf("post-solve verification: no alternative dependency of %s is satisfied", cp))
					}
					continue
				}
				dep := resolveUseDependencies(edge.DepAtom, flags)
				if dep == nil {
					continue
				}
				if !parentChanging && !changed[dep.CP()] && !removedNames[dep.CP()] {
					continue
				}
				if edge.Block {
					if !r.finalBlockSatisfied(dep, edge.StrongBlock, edge, removed) {
						r.verificationSubjects = append(r.verificationSubjects, dep.CP())
						addIssue(node, vi, parentChanging, r.displacedSlot(edge, flags), fmt.Sprintf("post-solve verification: %s remains blocked by %s", dep.CP(), cp))
					}
					continue
				}
				if !r.finalAtomSatisfiedInDomain(dep, removed, edge.Domain) {
					if parentChanging && r.previousBuildInput(edge, dep, removed) {
						continue
					}
					if parentChanging && repairDependency(dep, cp, edge.Domain) {
						continue
					}
					r.verificationSubjects = append(r.verificationSubjects, dep.CP())
					addIssue(node, vi, parentChanging, r.displacedSlot(edge, flags), fmt.Sprintf("post-solve verification: %s required by %s is not satisfied", dep.String(), cp))
				}
			}
		}
	}
	return repairAdded, slices.Compact(repairs)
}

func (r *resolver) verificationTransactionStateKey() string {
	parts := make([]string, 0, len(r.toInstall)+len(r.toUninstall))
	for key, action := range r.toInstall {
		identity := key
		if action != nil && action.Atom != nil {
			identity += "=" + action.Atom.String() + ":" + action.Slot + "::" + action.Repository
			flags := make([]string, 0, len(action.UseFlags))
			for flag, enabled := range action.UseFlags {
				flags = append(flags, fmt.Sprintf("%s=%t", flag, enabled))
			}
			sort.Strings(flags)
			identity += "[" + strings.Join(flags, ",") + "]"
		}
		parts = append(parts, "install="+identity)
	}
	for key, action := range r.toUninstall {
		identity := key
		if action != nil && action.Atom != nil {
			identity += "=" + action.Atom.String() + ":" + action.Slot + "::" + action.Repository
		}
		parts = append(parts, "uninstall="+identity)
	}
	sort.Strings(parts)
	return strings.Join(parts, "\x00")
}

// verificationRepairStateKey captures the transaction and accumulated
// constraints that a verifier repair is allowed to change. It intentionally
// excludes diagnostics and metrics, which change on every pass without making
// progress toward a valid plan.
func (r *resolver) verificationRepairStateKey() string {
	parts := make([]string, 0, len(r.toInstall)+len(r.toUninstall)+len(r.constraints))
	for key, action := range r.toInstall {
		identity := key
		if action != nil && action.Atom != nil {
			identity += "=" + action.Atom.String() + ":" + action.Slot + "::" + action.Repository
		}
		parts = append(parts, "install="+identity)
	}
	for key, action := range r.toUninstall {
		identity := key
		if action != nil && action.Atom != nil {
			identity += "=" + action.Atom.String() + ":" + action.Slot + "::" + action.Repository
		}
		parts = append(parts, "uninstall="+identity)
	}
	for key, constraints := range r.constraints {
		for _, constraint := range constraints {
			if constraint != nil {
				parts = append(parts, "constraint="+key+"="+constraint.String())
			}
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, "\x00")
}

func (r *resolver) scheduleVerificationRebuild(node *PkgNode, installed *VersionInfo, cause string) (bool, error) {
	if node == nil || node.Atom == nil || installed == nil {
		return false, nil
	}
	target := *node.Atom
	target.Version = nil
	target.Op = atom.OpNone
	target.Slot = installed.Slot
	target.Subslot = ""
	best := r.findMatchingVersion(node, &target)
	if best == nil || best.Version == nil || !best.Available || r.versionExcluded(node, best) {
		return false, nil
	}
	actionKey := versionActionKey(node.Atom.CP(), best)
	if _, exists := r.toInstall[actionKey]; exists {
		return false, nil
	}
	// The replacement is built with the current effective configuration. Old
	// installed USE belongs only to the installed instance while it remains in
	// the graph; carrying it onto a replacement invents package.use changes and
	// is especially damaging during Python/Ruby target transitions.
	action := mergeAction(best.Version, installed)
	resolved := bestVersionAtom(node.Atom, best)
	repair := &PkgAction{
		Atom: resolved, Action: action,
		Reason: "complete-graph repair: " + strings.TrimPrefix(cause, "post-solve verification: "),
		Slot:   best.Slot, Subslot: best.Subslot, Repository: best.Repository,
		SourceMetadataSHA256: best.sourceFingerprint(),
		RepositoryPath:       best.RepositoryPath, SrcURI: best.SrcURI, Restrict: best.Restrict, EAPI: best.EAPI, Properties: best.Properties,
		IUse:     best.IUse,
		UseFlags: r.candidateUseFlags(node, best),
	}
	if err := r.selectRepairMerge(node, best, repair); err != nil {
		return false, err
	}
	r.setInstall(actionKey, repair)
	if err := r.processDeps(node, best, resolved.String(), 1, DomainROOT); err != nil {
		return true, err
	}
	return true, nil
}

// A package reached by this solve is not an orphan just because its recipe
// disappeared. Preserve the requirements for the administrator reviewing it.
func (r *resolver) installedOnlyConflict(cp string, vi *VersionInfo, diagnostic string) ConflictDetail {
	detail := ConflictDetail{Kind: "post-solve-verification", Package: cp, Message: "post-solve verification: " + diagnostic + ". Still selected by the dependency graph"}
	if vi != nil {
		detail.Slot = vi.Slot
		detail.Requirements = slices.Clone(r.constraintCauses[cp+"|"+vi.Slot])
		for _, req := range detail.Requirements {
			if parent, ok := strings.CutPrefix(req.Reason, "dependency of "); ok {
				detail.Message += " as a dependency of " + parent
				break
			}
		}
	}
	detail.Message += ". Check reverse dependencies before removal"
	return detail
}

func versionDependenciesMention(vi *VersionInfo, names map[string]bool) bool {
	if vi == nil || len(names) == 0 {
		return false
	}
	raw := strings.Join([]string{
		vi.InstalledDepend, vi.InstalledRdepend, vi.InstalledBdepend, vi.InstalledIdepend, vi.InstalledPdepend,
		vi.Depend, vi.Rdepend, vi.Bdepend, vi.Idepend, vi.Pdepend,
	}, " ")
	for name := range names {
		if strings.Contains(raw, name) {
			return true
		}
	}
	return false
}

func versionDependenciesMentionTransaction(vi *VersionInfo, changed *transactionNames, removals map[string]*PkgAction) bool {
	if vi == nil {
		return false
	}
	fields := [...]string{
		vi.InstalledDepend, vi.InstalledRdepend, vi.InstalledBdepend, vi.InstalledIdepend, vi.InstalledPdepend,
		vi.Depend, vi.Rdepend, vi.Bdepend, vi.Idepend, vi.Pdepend,
	}
	if changed != nil {
		for _, field := range fields {
			if changed.matches(field) {
				return true
			}
		}
	}
	if len(removals) == 0 {
		return false
	}
	raw := strings.Join(fields[:], " ")
	for _, action := range removals {
		if action == nil || action.Atom == nil {
			continue
		}
		cp := action.Atom.CP()
		if !strings.Contains(raw, cp) {
			continue
		}
		// An exact-version dependency on a different installed slot cannot be
		// affected by this removal. This distinction is essential for LLVM,
		// Python, Ruby, and other multi-slot packages sharing one CP.
		versionPrefix := cp + "-"
		if strings.Contains(raw, versionPrefix) && action.Atom.Version != nil {
			if strings.Contains(raw, versionPrefix+action.Atom.Version.Raw) {
				return true
			}
			continue
		}
		if strings.Contains(raw, cp+":") && action.Slot != "" {
			if strings.Contains(raw, cp+":"+action.Slot) {
				return true
			}
			continue
		}
		return true
	}
	return false
}

func (r *resolver) finalVersions(node *PkgNode, removed map[string]bool) []*VersionInfo {
	if node == nil {
		return nil
	}
	bySlot := make(map[string]*VersionInfo)
	for _, vi := range node.Versions {
		r.metrics.CandidateEvaluations++
		if vi != nil && vi.Installed && !removed[versionActionKey(node.Atom.CP(), vi)] {
			bySlot[vi.Slot] = vi
		}
	}
	for _, vi := range node.Versions {
		r.metrics.CandidateEvaluations++
		if vi == nil || vi.Version == nil {
			continue
		}
		action := r.toInstall[versionActionKey(node.Atom.CP(), vi)]
		if action != nil && (action.Slot == "" || vi.Slot == action.Slot) {
			for slot, old := range bySlot {
				if old.Version != nil && old.Version.Raw == vi.Version.Raw && slot != vi.Slot {
					delete(bySlot, slot)
				}
			}
			bySlot[vi.Slot] = vi
		}
	}
	slots := make([]string, 0, len(bySlot))
	for slot := range bySlot {
		slots = append(slots, slot)
	}
	sort.Strings(slots)
	result := make([]*VersionInfo, 0, len(slots))
	for _, slot := range slots {
		result = append(result, bySlot[slot])
	}
	return result
}

func (r *resolver) finalAtomSatisfied(dep *atom.Atom, removed map[string]bool) bool {
	return r.finalAtomSatisfiedInDomain(dep, removed, DomainROOT)
}

func (r *resolver) finalAtomSatisfiedInDomain(dep *atom.Atom, removed map[string]bool, domain DependencyDomain) bool {
	return r.finalAtomExcept(dep, removed, domain, nil)
}

func (r *resolver) finalAtomExcept(dep *atom.Atom, removed map[string]bool, domain DependencyDomain, except *VersionInfo) bool {
	if dep == nil {
		return false
	}
	domain = r.effectiveDomain(domain)
	installed := r.config.InstalledByDomain[domain]
	if installed == nil {
		installed = r.graph
	}
	if r.finalPackageMatches(dep, removed, domain, installed, except) {
		return true
	}
	for _, graph := range []*DepGraph{r.graph, installed} {
		for _, cp := range graph.ProvidersOf[dep.CP()] {
			provider := graph.Packages[cp]
			if provider != nil && r.finalPackageMatches(providerConstraint(dep, provider), removed, domain, installed, nil) {
				return true
			}
		}
		if installed == r.graph {
			break
		}
	}
	return false
}

// A planned version replaces exactly its own slot in its own dependency
// root. The repository and installed nodes may come from separate graphs.
// Probe the transaction index directly instead of rebuilding the final
// package list and copying every removal for each dependency.
func (r *resolver) finalPackageMatches(dep *atom.Atom, removed map[string]bool, domain DependencyDomain, installed *DepGraph, except *VersionInfo) bool {
	cp := dep.CP()
	recipe := r.graph.Packages[cp]
	if recipe != nil {
		for _, vi := range recipe.Versions {
			if !sameBlockedVersion(vi, except) && r.packageVersionScheduledInDomain(recipe, vi, domain) && versionAtomMatches(recipe.Atom, dep, vi, r.candidateUseFlags(recipe, vi)) {
				return true
			}
		}
	}
	node := installed.Packages[cp]
	if node == nil {
		return false
	}
	for _, old := range node.Versions {
		if old == nil || !old.Installed || sameBlockedVersion(old, except) || removed[domainActionKey(versionActionKey(cp, old), domain)] {
			continue
		}
		if _, replaced := r.scheduledReplacement(recipe, old, domain); replaced {
			continue
		}
		if versionAtomMatches(node.Atom, dep, old, installedFlags(old)) {
			return true
		}
	}
	return false
}

// providerConstraint applies a virtual's version, slot and USE requirements to
// a concrete provider. PROVIDE uses the provider package's version; changing
// only the CP lets the ordinary atom matcher enforce all remaining semantics.
func providerConstraint(dep *atom.Atom, provider *PkgNode) *atom.Atom {
	if dep == nil || provider == nil || provider.Atom == nil {
		return dep
	}
	translated := *dep
	translated.Category = provider.Atom.Category
	translated.Package = provider.Atom.Package
	translated.UseFlags = append([]atom.UseFlag(nil), dep.UseFlags...)
	return &translated
}

func (r *resolver) anyOptionChanged(options []*DepAtom, changed map[string]bool) bool {
	for _, option := range options {
		if option != nil && option.Atom != nil && changed[option.Atom.CP()] {
			return true
		}
	}
	return false
}

func (r *resolver) useFlagEnabled(node *PkgNode, flag string) bool {
	return r.effectiveNodeUseFlags(node)[flag]
}

// conditionsEnabled evaluates the comma-separated conjunction emitted by
// depstring.CollectMeta for nested USE conditionals. A leading ! negates one
// condition, matching EAPI dependency syntax.
func conditionsEnabled(flags map[string]bool, condition string) bool {
	for _, raw := range strings.Split(condition, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		negated := strings.HasPrefix(raw, "!")
		name := strings.TrimPrefix(raw, "!")
		enabled := flags[name]
		if negated {
			enabled = !enabled
		}
		if !enabled {
			return false
		}
	}
	return true
}

func anyOfRequiresActiveOption(rawEAPI string) bool {
	return eapis.Lookup(rawEAPI).ActiveAnyOf
}

func (r *resolver) effectiveNodeUseFlags(node *PkgNode) map[string]bool {
	if node == nil {
		return make(map[string]bool)
	}
	cacheKey := node.Atom.CP()
	if r.effectiveNodeUseCache == nil {
		r.effectiveNodeUseCache = make(map[string]map[string]bool)
	}
	if cached, found := r.effectiveNodeUseCache[cacheKey]; found {
		return cached
	}
	flags := make(map[string]bool)
	best := node.GetBestVersion()
	if best != nil {
		for name, enabled := range best.UseFlags {
			flags[name] = enabled
		}
	}
	if r.portageConfig != nil {
		cpv, slot, repository := node.Atom.CP(), "", ""
		if best != nil {
			slot, repository = policySlot(best), best.Repository
			if best.Version != nil {
				cpv += "-" + best.Version.Raw
			}
		}
		stable := r.versionStableKeyword(cpv, best)
		for name, enabled := range r.portageConfig.EffectiveUseForStability(cpv, slot, repository, stable) {
			flags[name] = enabled
		}
	}
	for _, target := range r.targetAtoms {
		if target.CP() == node.Atom.CP() {
			for _, flag := range target.UseFlags {
				flags[flag.Name] = flag.Enabled
			}
		}
	}
	r.effectiveNodeUseCache[cacheKey] = flags
	return flags
}

// SortByDeps topologically sorts the install actions so that dependencies
// are installed before their dependents.
func SortByDeps(actions []PkgAction, g *DepGraph) []PkgAction {
	if len(actions) <= 1 {
		return actions
	}

	// build a map for quick lookup
	planMap := make(map[string]int) // CP -> index in actions
	for i, a := range actions {
		if a.Atom != nil {
			planMap[a.Atom.CP()] = i
		}
	}

	// compute in-degrees based on dependency relationships
	inDegree := make([]int, len(actions))
	depMap := make(map[int][]int) // action index -> list of dep action indices

	for i, a := range actions {
		if a.Atom == nil {
			continue
		}
		node := g.Packages[a.Atom.CP()]
		if node == nil {
			continue
		}
		for _, edge := range node.Deps {
			if edge.Block {
				continue
			}
			// handle any-of
			if len(edge.AnyOf) > 0 {
				for _, opt := range edge.AnyOf {
					if !opt.Block && opt.Atom != nil {
						if depIdx, ok := planMap[opt.Atom.CP()]; ok {
							depMap[depIdx] = append(depMap[depIdx], i)
							inDegree[i]++
						}
					}
				}
				continue
			}
			if edge.To != nil {
				if depIdx, ok := planMap[edge.To.Atom.CP()]; ok {
					depMap[depIdx] = append(depMap[depIdx], i)
					inDegree[i]++
				}
			}
		}
	}

	// Kahn's algorithm for topological sort
	var sorted []PkgAction
	var queue []int
	emitted := make([]bool, len(actions))

	for i := 0; i < len(actions); i++ {
		if inDegree[i] == 0 {
			queue = append(queue, i)
		}
	}

	for len(queue) > 0 {
		idx := queue[0]
		queue = queue[1:]
		if emitted[idx] {
			continue
		}
		emitted[idx] = true
		sorted = append(sorted, actions[idx])

		for _, dependent := range depMap[idx] {
			inDegree[dependent]--
			if inDegree[dependent] == 0 {
				queue = append(queue, dependent)
			}
		}
	}

	// if we couldn't sort all (cycle), append remaining in original order
	if len(sorted) < len(actions) {
		for i, a := range actions {
			if !emitted[i] {
				emitted[i] = true
				sorted = append(sorted, a)
			}
		}
	}

	return sorted
}

// sortPlannedActions orders the transaction using dependency metadata from the
// exact selected version. Package-level graph edges are only a compatibility
// fallback and are not authoritative for a real repository plan.
func (r *resolver) sortPlannedActions(actions []PkgAction) []PkgAction {
	if len(actions) <= 1 {
		return actions
	}
	out := r.plannedOrderGraph(actions)
	componentOf, components := stronglyConnectedPlanComponents(out, len(actions))
	componentOut := make(map[int][]int)
	componentInDegree := make([]int, len(components))
	seenComponentEdge := make(map[[2]int]bool)
	for before, afters := range out {
		for _, after := range afters {
			from, to := componentOf[before], componentOf[after]
			pair := [2]int{from, to}
			if from == to || seenComponentEdge[pair] {
				continue
			}
			seenComponentEdge[pair] = true
			componentOut[from] = append(componentOut[from], to)
			componentInDegree[to]++
		}
	}
	componentKey := make([]int, len(components))
	var builds *buildOrder
	for component := range components {
		if len(components[component]) > 1 {
			if builds == nil {
				builds = &buildOrder{required: make(map[[2]int]bool), phases: r.newPhaseOrder(actions)}
				builds.out = r.plannedOrderGraphFiltered(actions, builds)
			}
			components[component] = builds.order(components[component])
		}
		componentKey[component] = components[component][0]
	}
	queue := make([]int, 0, len(components))
	for component, degree := range componentInDegree {
		if degree == 0 {
			queue = append(queue, component)
		}
	}
	sort.Slice(queue, func(i, j int) bool { return componentKey[queue[i]] < componentKey[queue[j]] })
	result := make([]PkgAction, 0, len(actions))
	// An edge between components needs only one barrier. Serialize the
	// actions in a cycle, then make each outgoing edge wait for its tail.
	first := make([]int, len(components))
	for len(queue) > 0 {
		component := queue[0]
		queue = queue[1:]
		first[component] = len(result)
		for offset, actionIndex := range components[component] {
			action := actions[actionIndex]
			action.Prerequisites = nil
			if offset > 0 {
				action.Prerequisites = []string{ActionIdentity(result[len(result)-1])}
			}
			result = append(result, action)
		}
		for _, next := range componentOut[component] {
			componentInDegree[next]--
			if componentInDegree[next] == 0 {
				queue = append(queue, next)
				sort.Slice(queue, func(i, j int) bool { return componentKey[queue[i]] < componentKey[queue[j]] })
			}
		}
	}
	for from, successors := range componentOut {
		tail := first[from] + len(components[from]) - 1
		id := ActionIdentity(result[tail])
		for _, next := range successors {
			head := &result[first[next]]
			head.Prerequisites = append(head.Prerequisites, id)
		}
	}
	for i := range result {
		sort.Strings(result[i].Prerequisites)
	}
	return result
}

func (r *resolver) plannedOrderGraph(actions []PkgAction) map[int][]int {
	return r.plannedOrderGraphFiltered(actions, nil)
}

func (r *resolver) plannedOrderGraphFiltered(actions []PkgAction, builds *buildOrder) map[int][]int {
	index := make(map[string][]int, len(actions))
	for i := range actions {
		if actions[i].Atom != nil {
			index[actions[i].Atom.CP()] = append(index[actions[i].Atom.CP()], i)
		}
	}
	out := make(map[int][]int)
	seen := make(map[[2]int]bool)
	add := func(before, after int) {
		pair := [2]int{before, after}
		if before == after || seen[pair] {
			return
		}
		seen[pair] = true
		out[before] = append(out[before], after)
	}
	if len(r.blockOrder)+len(r.departureOrder) > 0 {
		pos := map[string]int{}
		for i, a := range actions {
			pos[ActionIdentity(a)] = i
		}
		addOrders := func(orders map[string][]string, blocker bool) {
			for requester, requires := range orders {
				after, ok := pos[requester]
				if !ok {
					continue
				}
				for _, pre := range requires {
					if before, found := pos[pre]; found {
						add(before, after)
						if builds != nil && blocker {
							builds.required[[2]int{before, after}] = true
						}
					}
				}
			}
		}
		addOrders(r.blockOrder, true)
		addOrders(r.departureOrder, false)
	}
	for parentIndex := range actions {
		action := &actions[parentIndex]
		vi, node := r.versionForAction(action)
		if vi == nil || node == nil {
			continue
		}
		edges, err := r.dependenciesForVersion(node, vi)
		if err != nil {
			continue
		}
		for _, edge := range edges {
			if builds != nil && edge.Type != DepTypeBuild && edge.Type != DepTypeDepend && edge.Type != DepTypeInstall {
				continue
			}
			parentFlags := edge.UseFlags
			if parentFlags == nil {
				parentFlags = action.UseFlags
			}
			if edge.Block || (edge.UseCond != "" && !conditionsEnabled(parentFlags, edge.UseCond)) {
				continue
			}
			var dependencies []*atom.Atom
			if len(edge.AnyOf) > 0 {
				for _, option := range edge.AnyOf {
					if option != nil && !option.Block && option.Atom != nil && (option.UseCond == "" || conditionsEnabled(parentFlags, option.UseCond)) {
						dependencies = append(dependencies, option.Atom)
					}
				}
			} else if edge.DepAtom != nil {
				dependencies = append(dependencies, edge.DepAtom)
			}
			for _, dependency := range dependencies {
				dependency = resolveUseDependencies(dependency, parentFlags)
				domain := r.effectiveDomain(edge.Domain)
				if domain == DomainROOT && dependency.SlotOp == atom.SlotOpEq {
					r.orderRetiringSlots(actions, index[dependency.CP()], dependency, parentIndex, add)
				}
				for _, depIndex := range plannedDependencyIndices(actions, index, dependency, domain) {
					if builds != nil && r.installedBuildProvider(actions[depIndex], dependency) == nil {
						builds.required[[2]int{depIndex, parentIndex}] = true
					}
					if edge.Type == DepTypePost {
						add(parentIndex, depIndex)
					} else {
						add(depIndex, parentIndex)
					}
				}
			}
		}
	}
	for dependentIndex := range actions {
		if builds != nil {
			continue
		}
		providerCP := actions[dependentIndex].RebuildAfterCP
		if providerCP == "" {
			continue
		}
		for _, providerIndex := range index[providerCP] {
			add(providerIndex, dependentIndex)
		}
	}
	return out
}

func stronglyConnectedPlanComponents(out map[int][]int, count int) ([]int, [][]int) {
	indices := make([]int, count)
	lowLink := make([]int, count)
	onStack := make([]bool, count)
	for i := range indices {
		indices[i] = -1
	}
	stack := make([]int, 0, count)
	nextIndex := 0
	componentOf := make([]int, count)
	var components [][]int
	var visit func(int)
	visit = func(node int) {
		indices[node], lowLink[node] = nextIndex, nextIndex
		nextIndex++
		stack = append(stack, node)
		onStack[node] = true
		for _, next := range out[node] {
			if indices[next] == -1 {
				visit(next)
				if lowLink[next] < lowLink[node] {
					lowLink[node] = lowLink[next]
				}
			} else if onStack[next] && indices[next] < lowLink[node] {
				lowLink[node] = indices[next]
			}
		}
		if lowLink[node] != indices[node] {
			return
		}
		component := len(components)
		var members []int
		for {
			last := len(stack) - 1
			member := stack[last]
			stack = stack[:last]
			onStack[member] = false
			componentOf[member] = component
			members = append(members, member)
			if member == node {
				break
			}
		}
		components = append(components, members)
	}
	for node := 0; node < count; node++ {
		if indices[node] == -1 {
			visit(node)
		}
	}
	return componentOf, components
}

func (r *resolver) versionForAction(action *PkgAction) (*VersionInfo, *PkgNode) {
	if action == nil || action.Atom == nil {
		return nil, nil
	}
	node := r.graph.Packages[action.Atom.CP()]
	if node == nil {
		return nil, nil
	}
	for _, vi := range node.Versions {
		if vi == nil || vi.Version == nil || action.Atom.Version == nil {
			continue
		}
		if vi.Version.Raw == action.Atom.Version.Raw && (action.Slot == "" || vi.Slot == action.Slot) &&
			(action.Repository == "" || vi.Repository == action.Repository) {
			return vi, node
		}
	}
	return nil, node
}

func plannedDependencyIndices(actions []PkgAction, index map[string][]int, dependency *atom.Atom, domain DependencyDomain) []int {
	if dependency == nil {
		return nil
	}
	var result []int
	for _, candidate := range index[dependency.CP()] {
		action := &actions[candidate]
		if action.Atom == nil {
			continue
		}
		if dependency.Repo != "" && action.Repository != dependency.Repo {
			continue
		}
		if normalizedActionDomain(action.Domain) != normalizedActionDomain(domain) {
			continue
		}
		if atomMatches(action.Atom, dependency, action.Slot, action.Subslot, action.UseFlags, action.Atom.Version) {
			result = append(result, candidate)
		}
	}
	return result
}

// atomMatches checks whether an installed version of a package satisfies a
// dependency atom constraint. The category and package must match; the version,
// slot, subslot, and USE flags are checked according to their respective
// operators in the constraint.
// pkgVersion is the optional version of the package being checked.
func atomMatches(installed *atom.Atom, constraint *atom.Atom, slot, subslot string, useFlags map[string]bool, pkgVersion *atom.Version) bool {
	if installed == nil || constraint == nil {
		return false
	}

	if installed.Category != constraint.Category || installed.Package != constraint.Package {
		return false
	}

	// A graph node can carry a representative version from another
	// slot. Only an explicit dependency operator constrains that version.
	if constraint.Op != atom.OpNone && !constraint.MatchesVersion(pkgVersion) {
		return false
	}

	// slot constraint
	if constraint.Slot != "" && constraint.SlotOp != atom.SlotOpStar {
		if slot != constraint.Slot {
			return false
		}
	}
	if constraint.Subslot != "" {
		if atom.EffectiveSubslot(slot, subslot) != constraint.Subslot {
			return false
		}
	}

	// slot operator * means any slot — always satisfied
	// slot operator = means slot must match, subslot change triggers rebuild
	// (subslot equality not required for satisfaction, rebuild handled externally)

	// USE flag constraints
	for _, f := range constraint.UseFlags {
		enabled, ok := useFlags[f.Name]
		if !ok {
			if f.Default != nil {
				enabled, ok = *f.Default, true
			}
		}
		if !ok {
			// Without an explicit (+)/(-) default, a flag absent from the
			// candidate's IUSE cannot satisfy either polarity of a USE dep.
			return false
		}
		if enabled != f.Enabled {
			return false
		}
	}

	return true
}

func versionAtomMatches(packageAtom, constraint *atom.Atom, version *VersionInfo, useFlags map[string]bool) bool {
	if version == nil || constraint == nil {
		return false
	}
	if constraint.Repo != "" && version.Repository != constraint.Repo {
		return false
	}
	return atomMatches(packageAtom, constraint, version.Slot, version.Subslot, useFlags, version.Version)
}

// VersionMatchesConstraint reports whether one indexed version satisfies a
// package constraint using the version's effective USE state. Read-only tools
// use this to avoid implementing a subtly different atom matcher.
func VersionMatchesConstraint(packageAtom, constraint *atom.Atom, version *VersionInfo) bool {
	if version == nil || constraint == nil {
		return false
	}
	flags := version.UseFlags
	if len(constraint.UseFlags) != 0 {
		// A standalone query has no enabled caller flags. A sparse USE map
		// still needs IUSE to distinguish disabled from absent declarations.
		constraint = resolveUseDependencies(constraint, nil)
		if version.IUse != "" {
			flags = declaredUseFlags(version)
		}
	}
	return versionAtomMatches(packageAtom, constraint, version, flags)
}

func resolveUseDependencies(input *atom.Atom, parentUse map[string]bool) *atom.Atom {
	return atom.ResolveUseDependencies(input, parentUse)
}

func mustParseAtom(s string) *atom.Atom {
	a, err := atom.Parse(s)
	if err != nil {
		// best-effort: create minimal atom from the CP
		parts := strings.SplitN(s, "/", 2)
		if len(parts) == 2 {
			return &atom.Atom{Category: parts[0], Package: parts[1]}
		}
		return &atom.Atom{Package: s}
	}
	return a
}

func bestVersionAtom(base *atom.Atom, vi *VersionInfo) *atom.Atom {
	if base == nil {
		return nil
	}
	a := &atom.Atom{
		Category: base.Category,
		Package:  base.Package,
		Slot:     vi.Slot,
		Subslot:  vi.Subslot,
	}
	if vi.Version != nil {
		a.Version = vi.Version
	}
	return a
}

// versionedConstraintAtom pins a selected version without discarding the slot,
// repository or USE requirements that caused it to be selected.
func versionedConstraintAtom(constraint *atom.Atom, vi *VersionInfo) *atom.Atom {
	if constraint == nil {
		return bestVersionAtom(nil, vi)
	}
	a := *constraint
	a.Op = atom.OpEq
	a.Version = vi.Version
	a.Slot = vi.Slot
	a.Subslot = vi.Subslot
	a.UseFlags = append([]atom.UseFlag(nil), constraint.UseFlags...)
	return &a
}

func versionedDependencyAtom(node *PkgNode, constraint *atom.Atom, vi *VersionInfo) *atom.Atom {
	if node != nil && node.Atom != nil && constraint != nil && node.Atom.CP() != constraint.CP() {
		a := bestVersionAtom(node.Atom, vi)
		a.UseFlags = append([]atom.UseFlag(nil), constraint.UseFlags...)
		return a
	}
	return versionedConstraintAtom(constraint, vi)
}

func useFlagsChanged(old, new map[string]bool) bool {
	if len(old) != len(new) {
		return true
	}
	for k, v := range old {
		if nv, ok := new[k]; !ok || nv != v {
			return true
		}
	}
	return false
}

// newUseChanged compares effective values over the union of the old and new
// declared IUSE domains. VDB USE also contains implicit profile flags (ARCH,
// USE_EXPAND_IMPLICIT, and similar values) that are valid dependency state but
// are not IUSE additions/removals and therefore must not cause --newuse rebuilds.
func newUseChanged(installed, candidate *VersionInfo, candidateFlags map[string]bool) bool {
	if installed == nil || candidate == nil {
		return useFlagsChanged(installedFlags(installed), candidateFlags)
	}
	oldDomain := installed.InstalledIUseFlags
	if oldDomain == nil {
		// Synthetic and legacy snapshots predate the separate IUSE domain. Their
		// installed map intentionally retains the old test/fixture semantics.
		oldDomain = installedFlags(installed)
	}
	newDomain := candidate.UseFlags
	oldFlags := installedFlags(installed)
	for flag := range oldDomain {
		if _, exists := newDomain[flag]; !exists || oldFlags[flag] != candidateFlags[flag] {
			return true
		}
	}
	for flag := range newDomain {
		if _, exists := oldDomain[flag]; !exists || oldFlags[flag] != candidateFlags[flag] {
			return true
		}
	}
	return false
}

func (r *resolver) newUseChanged(node *PkgNode, installed, candidate *VersionInfo, candidateFlags map[string]bool) bool {
	if installed == nil || candidate == nil || r.portageConfig == nil || node == nil || node.Atom == nil {
		return newUseChanged(installed, candidate, candidateFlags)
	}
	oldDomain := installed.InstalledIUseFlags
	if oldDomain == nil {
		oldDomain = installedFlags(installed)
	}
	cpv := node.Atom.CP()
	if candidate.Version != nil {
		cpv += "-" + candidate.Version.Raw
	}
	stable := r.versionStableKeyword(cpv, candidate)
	oldFlags := installedFlags(installed)
	fixedFlag := func(flag string) bool {
		return r.portageConfig.UseMaskedFor(cpv, policySlot(candidate), candidate.Repository, flag, stable) ||
			r.portageConfig.UseForcedFor(cpv, policySlot(candidate), candidate.Repository, flag, stable)
	}
	for flag := range oldDomain {
		if _, exists := candidate.UseFlags[flag]; exists {
			if oldFlags[flag] != candidateFlags[flag] {
				return true
			}
		} else if oldFlags[flag] || !fixedFlag(flag) {
			return true
		}
	}
	for flag := range candidate.UseFlags {
		if _, existed := oldDomain[flag]; existed {
			continue
		}
		// Repository md5-cache IUSE includes implicit USE_EXPAND values while
		// installed VDB IUSE normally contains only the ebuild-declared domain.
		// Those implicit values belong in effective USE, not in --newuse's
		// added/removed-IUSE comparison.
		if _, implicit := slices.BinarySearch(r.implicitIUSE, flag); implicit || r.implicitUseExpandFlag(flag) {
			continue
		}
		// Mask/force policy excludes IUSE additions and removals from --newuse
		// only when they do not change the enabled state recorded at build time.
		if candidateFlags[flag] || !fixedFlag(flag) {
			return true
		}
	}
	return false
}

// Installed and available instances can share CPV, slot and repository
// while carrying different KEYWORDS and subslot. As with baseUseByVersion,
// cache only for the exact immutable graph candidate.
func (r *resolver) candidateKeywords(cpv string, vi *VersionInfo) portage.KeywordStatus {
	if status, ok := r.keywordCache[vi]; ok {
		return status
	}
	if r.keywordCache == nil {
		r.keywordCache = make(map[*VersionInfo]portage.KeywordStatus)
	}
	status := r.portageConfig.KeywordStatusFor(cpv, policySlot(vi), vi.Repository, vi.Keywords, r.resolverArch())
	r.keywordCache[vi] = status
	return status
}

func (r *resolver) versionStableKeyword(cpv string, vi *VersionInfo) bool {
	return r.portageConfig != nil && vi != nil && r.candidateKeywords(cpv, vi).Stable
}

func effectiveUseChanged(old, new map[string]bool) bool {
	for flag, enabled := range old {
		if enabled && !new[flag] {
			return true
		}
	}
	for flag, enabled := range new {
		if enabled && !old[flag] {
			return true
		}
	}
	return false
}

func installedFlags(version *VersionInfo) map[string]bool {
	if version == nil {
		return nil
	}
	if version.InstalledUseFlags != nil {
		return version.InstalledUseFlags
	}
	return version.UseFlags
}

func (r *resolver) getUseFlags(cp string) map[string]bool {
	return r.getUseFlagsFor(cp, "", "")
}

func (r *resolver) getUseFlagsFor(cpv, slot, repo string) map[string]bool {
	if r.portageConfig == nil {
		return make(map[string]bool)
	}
	return r.portageConfig.EffectiveUseFor(cpv, slot, repo)
}

func (r *resolver) isPackageProvided(requirement *atom.Atom) bool {
	if r.portageConfig == nil || requirement == nil {
		return false
	}
	for _, entry := range r.portageConfig.PackageProvided {
		provided, err := atom.Parse(entry)
		if err != nil {
			continue
		}
		if provided.CP() != requirement.CP() || provided.Version == nil {
			continue
		}
		cpv := provided.CP() + "-" + provided.Version.Raw
		if portage.PackageAtomMatches(requirement.String(), cpv, provided.Slot, provided.Repo) {
			return true
		}
	}
	return false
}

func (r *resolver) keywordAccepted(keywords string) bool {
	return r.portageConfig.KeywordAccepted(keywords, r.resolverArch())
}

func (r *resolver) versionKeywordAccepted(node *PkgNode, vi *VersionInfo) bool {
	if vi == nil {
		return false
	}
	if r.portageConfig == nil || node == nil || vi.Version == nil {
		return r.keywordAccepted(vi.Keywords)
	}
	if status, ok := r.keywordCache[vi]; ok {
		return status.Accepted
	}
	return r.candidateKeywords(node.Atom.CP()+"-"+vi.Version.Raw, vi).Accepted
}

func applyKeywordChanges(previous, changes []string) []string {
	state := append([]string(nil), previous...)
	for _, change := range changes {
		if change == "-*" {
			state = nil
			continue
		}
		remove := strings.TrimPrefix(change, "-")
		filtered := state[:0]
		for _, current := range state {
			if current != remove {
				filtered = append(filtered, current)
			}
		}
		state = filtered
		if !strings.HasPrefix(change, "-") {
			state = append(state, change)
		}
	}
	return state
}

func keywordSetAccepts(keywords string, accepted []string, arch string) bool {
	for _, allow := range accepted {
		if allow == "**" {
			return true
		}
		for _, keyword := range strings.Fields(keywords) {
			if strings.HasPrefix(keyword, "-") {
				continue
			}
			if allow == keyword || allow == "*" && !strings.HasPrefix(keyword, "~") ||
				allow == "~*" && strings.HasPrefix(keyword, "~") ||
				allow == arch && keyword == arch {
				return true
			}
		}
	}
	return false
}

func gentooRuntimeArch(goarch string) string {
	if goarch == "386" {
		return "x86"
	}
	return goarch
}

type candidateCacheEntry struct {
	version             *VersionInfo
	requiredUseRejected *VersionInfo
	versions            []*VersionInfo
}

func (r *resolver) findMatchingVersion(node *PkgNode, constraint *atom.Atom) *VersionInfo {
	return r.matchingCandidate(node, constraint).version
}

// Retain the best rejected candidate for exact requests and actionable
// diagnostics without allowing a masked version into a dependency choice.
func (r *resolver) matchingCandidate(node *PkgNode, constraint *atom.Atom) candidateCacheEntry {
	if node == nil || constraint == nil {
		return candidateCacheEntry{}
	}
	cacheKey := "one\x00" + node.Atom.CP() + "\x00" + constraint.String() + "\x00" + strconv.FormatUint(r.useOverrideGeneration, 10)
	if r.candidateCache == nil {
		r.candidateCache = make(map[string]candidateCacheEntry)
	}
	if cached, found := r.candidateCache[cacheKey]; found {
		r.metrics.CandidateCacheHits++
		return cached
	}
	r.metrics.CandidateCacheMisses++
	var entry candidateCacheEntry
	for _, vi := range node.Versions {
		if r.checkContext() != nil {
			return candidateCacheEntry{}
		}
		if vi == nil || vi.EAPI != "" && !eapis.Lookup(vi.EAPI).Known || !vi.Installed && r.versionExcluded(node, vi) {
			continue
		}
		if !versionAtomMatches(node.Atom, constraint, vi, r.candidateUseFlags(node, vi)) {
			continue
		}
		if r.versionMaskStatus(node, vi).Masked {
			continue
		}
		if !vi.Installed && !r.versionKeywordAccepted(node, vi) {
			continue
		}
		if !betterVersionCandidate(vi, entry.version) {
			continue
		}
		if r.requiredUseError(node, vi) != nil {
			if betterVersionCandidate(vi, entry.requiredUseRejected) {
				entry.requiredUseRejected = vi
			}
		} else {
			entry.version = vi
		}
	}
	r.candidateCache[cacheKey] = entry
	return entry
}

func (r *resolver) findVersionSatisfyingAll(node *PkgNode, slot string, constraints []*atom.Atom) *VersionInfo {
	choices := r.versionsSatisfyingAll(node, slot, constraints)
	if len(choices) == 0 {
		return nil
	}
	return choices[0]
}

// constraintString formats a parsed atom once. Atoms never change after parsing.
func (r *resolver) constraintString(a *atom.Atom) string {
	text, ok := r.constraintText[a]
	if !ok {
		if r.constraintText == nil {
			r.constraintText = make(map[*atom.Atom]string)
		}
		text = a.String()
		r.constraintText[a] = text
	}
	return text
}

func (r *resolver) versionsSatisfyingAll(node *PkgNode, slot string, constraints []*atom.Atom) []*VersionInfo {
	if node == nil {
		return nil
	}
	keyParts := []string{"all", node.Atom.CP(), slot, strconv.FormatUint(r.useOverrideGeneration, 10)}
	for _, constraint := range constraints {
		keyParts = append(keyParts, r.constraintString(constraint))
	}
	cacheKey := strings.Join(keyParts, "\x00")
	if r.candidateCache == nil {
		r.candidateCache = make(map[string]candidateCacheEntry)
	}
	if cached, found := r.candidateCache[cacheKey]; found {
		r.metrics.CandidateCacheHits++
		return cached.versions
	}
	r.metrics.CandidateCacheMisses++
	var result []*VersionInfo
	for _, vi := range node.Versions {
		if r.checkContext() != nil {
			return nil
		}
		if vi == nil || vi.Slot != slot || (!vi.Installed && !vi.Available) || !vi.Installed && r.versionExcluded(node, vi) || r.versionMaskStatus(node, vi).Masked {
			continue
		}
		if !vi.Installed && !r.versionKeywordAccepted(node, vi) {
			continue
		}
		matches := true
		for _, constraint := range constraints {
			if !versionAtomMatches(node.Atom, constraint, vi, r.candidateUseFlags(node, vi)) {
				matches = false
				break
			}
		}
		if matches && r.requiredUseError(node, vi) == nil {
			result = append(result, vi)
		}
	}
	sort.SliceStable(result, func(i, j int) bool { return betterVersionCandidate(result[i], result[j]) })
	r.candidateCache[cacheKey] = candidateCacheEntry{versions: result}
	return result
}

func (r *resolver) versionExcluded(node *PkgNode, vi *VersionInfo) bool {
	if node == nil || node.Atom == nil || vi == nil {
		return false
	}
	if r.config.heldSlots != nil && r.config.heldSlots[worldSlot{node.Atom.CP(), vi.Slot}] {
		return true
	}
	for _, excluded := range r.config.Exclude {
		if portage.PackageAtomMatches(excluded, versionedCP(node.Atom.CP(), vi), policySlot(vi), vi.Repository) {
			return true
		}
	}
	return false
}

func (r *resolver) slotConflictCandidates(node *PkgNode, slot string, constraints []*atom.Atom) []ConflictCandidate {
	if node == nil || node.Atom == nil {
		return nil
	}
	var result []ConflictCandidate
	appendState := func(vi *VersionInfo, state string, flags map[string]bool, visible bool, visibility string) {
		cpv := node.Atom.CP()
		if vi.Version != nil {
			cpv += "-" + vi.Version.Raw
		}
		candidate := ConflictCandidate{CPV: cpv, State: state, Repository: vi.Repository, Visible: visible, Visibility: visibility}
		for _, constraint := range constraints {
			if versionAtomMatches(node.Atom, constraint, vi, flags) {
				candidate.Satisfies = append(candidate.Satisfies, constraint.String())
			} else {
				candidate.Rejects = append(candidate.Rejects, constraint.String())
			}
		}
		result = append(result, candidate)
	}
	for _, vi := range node.Versions {
		if vi == nil || vi.Slot != slot {
			continue
		}
		if vi.Installed {
			appendState(vi, "installed", installedFlags(vi), true, "")
		}
		if vi.Available {
			visible, why := true, ""
			if status := r.versionMaskStatus(node, vi); status.Masked {
				visible, why = false, "masked by "+status.Source
			} else if !r.versionKeywordAccepted(node, vi) {
				visible, why = false, r.keywordRejectionReason(node, vi)
			}
			appendState(vi, "available", r.candidateUseFlags(node, vi), visible, why)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].CPV != result[j].CPV {
			return result[i].CPV < result[j].CPV
		}
		return result[i].State < result[j].State
	})
	return result
}

// Some graph producers supply only enabled flags. Fill declarations from
// IUSE first so explicit state always wins over a default.
func declaredUseFlags(vi *VersionInfo) map[string]bool {
	base := depstring.IUSEDefaults(vi.IUse)
	for flag, enabled := range vi.UseFlags {
		base[flag] = enabled
	}
	return base
}

func (r *resolver) candidateUseFlags(node *PkgNode, vi *VersionInfo) map[string]bool {
	if vi == nil {
		return map[string]bool{}
	}
	if node == nil {
		return cloneBoolMap(vi.UseFlags)
	}
	if r.baseUseByVersion == nil {
		r.baseUseByVersion = make(map[*VersionInfo]map[string]bool)
	}
	base, found := r.baseUseByVersion[vi]
	if !found {
		base = declaredUseFlags(vi)
		cp := node.Atom.CP()
		cpv := cp
		if vi.Version != nil {
			cpv += "-" + vi.Version.Raw
		}
		if r.portageConfig != nil {
			arch := r.portageConfig.MakeConf["ARCH"]
			if arch == "" {
				arch = gentooRuntimeArch(runtime.GOARCH)
			}
			// Project policy onto IUSE directly. ARCH and implicit USE_EXPAND
			// flags also participate in dependencies. Synthetic versions without
			// metadata retain the full configuration for compatibility.
			if r.useIndex == nil {
				r.useIndex = r.portageConfig.NewUseIndex()
				r.implicitIUSE = r.portageConfig.ImplicitIUSE()
			}
			for _, name := range r.implicitIUSE {
				if _, declared := base[name]; !declared {
					base[name] = false
				}
			}
			r.useIndex.Apply(cp, cpv, policySlot(vi), vi.Repository, r.versionStableKeyword(cpv, vi), func(name string, enabled bool) {
				if _, declared := base[name]; declared || (vi.UseFlags == nil && !vi.DependencyMetadataKnown) || name == arch || r.implicitUseExpandFlag(name) {
					base[name] = enabled
				}
			})
		}
		r.baseUseByVersion[vi] = base
	}
	key := r.versionKey(node, vi)
	overrides := r.useOverrides[key]
	if len(overrides) == 0 {
		// Base candidate USE maps are immutable after construction. Returning the
		// shared map avoids cloning the complete IUSE domain for every read-only
		// constraint check; callers that apply a hypothetical override clone below.
		return base
	}
	flags := cloneBoolMap(base)
	for name, enabled := range overrides {
		flags[name] = enabled
	}
	return flags
}

func normalizedImplicitUsePrefixes(config *portage.Config) []string {
	if config == nil {
		return nil
	}
	prefixes := make([]string, 0, len(config.UseExpandImplicit))
	for _, variable := range config.UseExpandImplicit {
		// Retain legacy prefix matching only for partial in-memory configs.
		if config.ProfilePath != "" || config.MakeConf["USE_EXPAND_VALUES_"+variable] != "" {
			continue
		}
		prefix := strings.ToLower(strings.TrimSpace(variable)) + "_"
		if prefix != "_" {
			prefixes = append(prefixes, prefix)
		}
	}
	return prefixes
}

func (r *resolver) implicitUseExpandFlag(flag string) bool {
	if r == nil || r.portageConfig == nil {
		return false
	}
	if r.implicitUsePrefixes == nil && len(r.portageConfig.UseExpandImplicit) != 0 {
		r.implicitUsePrefixes = normalizedImplicitUsePrefixes(r.portageConfig)
	}
	for _, prefix := range r.implicitUsePrefixes {
		if strings.HasPrefix(flag, prefix) && len(flag) > len(prefix) {
			return true
		}
	}
	return false
}

func versionKey(node *PkgNode, vi *VersionInfo) string {
	if node == nil || node.Atom == nil || vi == nil {
		return ""
	}
	key := node.Atom.CP() + "|" + vi.Slot
	if vi.Version != nil {
		key += "|" + vi.Version.Raw
	}
	key += "|" + vi.Repository
	return key
}

func (r *resolver) versionKey(node *PkgNode, vi *VersionInfo) string {
	if vi == nil {
		return ""
	}
	if key, found := r.versionKeyCache[vi]; found {
		return key
	}
	if r.versionKeyCache == nil {
		r.versionKeyCache = make(map[*VersionInfo]string)
	}
	key := versionKey(node, vi)
	r.versionKeyCache[vi] = key
	return key
}

func policyContainsFlag(flags []string, name string) bool {
	for _, flag := range flags {
		if strings.TrimPrefix(flag, "-") == name {
			return true
		}
	}
	return false
}

// findMatchingVersionWithUseChanges keeps a visible candidate in the
// hypothetical plan when its only mismatch is a mutable dependency USE flag.
// The plan remains blocked by an actionable conflict until the user accepts
// the package.use change.
func (r *resolver) findMatchingVersionWithUseChanges(node *PkgNode, constraint *atom.Atom, requester, useCondition string) *VersionInfo {
	best, bestChanges := r.matchingVersionUseChanges(node, constraint)
	if best == nil {
		return nil
	}
	key := r.versionKey(node, best)
	var rendered []string
	for flag, enabled := range bestChanges {
		r.setUseOverride(key, flag, enabled)
		if enabled {
			rendered = append(rendered, flag)
		} else {
			rendered = append(rendered, "-"+flag)
		}
	}
	depKey := node.Atom.CP()
	if best.Version != nil {
		depKey += "-" + best.Version.Raw + ":" + best.Slot + "::" + best.Repository
	}
	r.deleteSeenDep(depKey)
	if best.Version != nil {
		actionKey := versionActionKey(node.Atom.CP(), best)
		if existing := r.toInstall[actionKey]; existing != nil {
			updated := *existing
			updated.UseFlags = r.candidateUseFlags(node, best)
			r.setInstall(actionKey, &updated)
		}
	}
	sort.Strings(rendered)
	changeKey := node.Atom.CP() + ":" + strings.Join(rendered, ",")
	if !r.useChangeSeen[changeKey] {
		r.setUseChangeSeen(changeKey, true)
		message := fmt.Sprintf("USE changes are necessary to proceed: %s %s", node.Atom.CP(), strings.Join(rendered, " "))
		message += "\n" + portageAppendHint("USE settings", "package.use", node.Atom.CP(), versionedCP(node.Atom.CP(), best), rendered)
		r.conflicts = append(r.conflicts, message)
		alternatives := []ConflictAlternative{{
			Kind: "package-use", Package: node.Atom.CP(), Requester: requester,
			UseChanges: append([]string(nil), rendered...),
			Summary:    fmt.Sprintf("change USE for %s", node.Atom.CP()),
		}}
		if changes, ok := deactivateSimpleUseCondition(useCondition); ok && requester != "" {
			alternatives = append(alternatives, ConflictAlternative{
				Kind: "requester-use", Package: requester, Requester: requester,
				UseChanges: changes, Summary: fmt.Sprintf("disable the dependency in %s", requester),
			})
		}
		if requester != "" {
			alternatives = append(alternatives, ConflictAlternative{
				Kind: "remove-requester", Package: requester, Requester: requester,
				Summary: fmt.Sprintf("remove %s instead", requester),
			})
		}
		if root, condition, ok := r.directTargetPath(requester); ok && root != requester {
			if changes, valid := deactivateSimpleUseCondition(condition); valid {
				alternatives = append(alternatives, ConflictAlternative{
					Kind: "requester-use", Package: root, Requester: root,
					UseChanges: changes, Summary: fmt.Sprintf("disable the dependency path in %s", root),
				})
			}
			alternatives = append(alternatives, ConflictAlternative{
				Kind: "remove-requester", Package: root, Requester: root,
				Summary: fmt.Sprintf("remove %s instead", root),
			})
		}
		r.conflictDetails = append(r.conflictDetails, ConflictDetail{
			Kind: "use-change", Package: node.Atom.CP(), Slot: best.Slot, Message: message,
			Requirements: []ConflictRequirement{{Atom: constraint.String(), Reason: "dependency of " + requester}},
			Alternatives: alternatives,
		})
	}
	return best
}

func deactivateSimpleUseCondition(condition string) ([]string, bool) {
	parts := strings.Split(condition, ",")
	if len(parts) != 1 {
		return nil, false
	}
	raw := strings.TrimSpace(parts[0])
	if raw == "" {
		return nil, false
	}
	negated := strings.HasPrefix(raw, "!")
	name := strings.TrimPrefix(raw, "!")
	if name == "" || strings.ContainsAny(name, " \t!?(),") {
		return nil, false
	}
	if negated {
		return []string{name}, true
	}
	return []string{"-" + name}, true
}

// matchingVersionUseChanges previews a mutable USE repair without changing
// resolver state. Any-of selection uses it to compare alternatives before the
// chosen branch transaction commits its package.use requirement.
func (r *resolver) matchingVersionUseChanges(node *PkgNode, constraint *atom.Atom) (*VersionInfo, map[string]bool) {
	if node == nil || constraint == nil || len(constraint.UseFlags) == 0 {
		return nil, nil
	}
	withoutUse := *constraint
	withoutUse.UseFlags = nil
	var best *VersionInfo
	var bestChanges map[string]bool
	for _, vi := range node.Versions {
		if vi == nil || !vi.Available || r.versionExcluded(node, vi) || !versionAtomMatches(node.Atom, &withoutUse, vi, r.candidateUseFlags(node, vi)) ||
			r.versionMaskStatus(node, vi).Masked || !r.versionKeywordAccepted(node, vi) {
			continue
		}
		current := r.candidateUseFlags(node, vi)
		changes := make(map[string]bool)
		mutable := true
		cpv := node.Atom.CP()
		if vi.Version != nil {
			cpv += "-" + vi.Version.Raw
		}
		for _, required := range constraint.UseFlags {
			value, declared := current[required.Name]
			if !declared {
				// A default can satisfy a missing flag, but package.use
				// cannot change it.
				if required.Default == nil || *required.Default != required.Enabled {
					mutable = false
					break
				}
				continue
			}
			if value == required.Enabled {
				continue
			}
			if _, exists := vi.UseFlags[required.Name]; !exists {
				// Do not propose changes to profile-only flags.
				if _, explicit := depstring.IUSEDefaults(vi.IUse)[required.Name]; !explicit {
					mutable = false
					break
				}
			}
			if r.portageConfig != nil {
				masked := append([]string(nil), r.portageConfig.UseMask...)
				masked = append(masked, r.portageConfig.PackageUseMaskFor(cpv, policySlot(vi), vi.Repository)...)
				forced := append([]string(nil), r.portageConfig.UseForce...)
				forced = append(forced, r.portageConfig.PackageUseForceFor(cpv, policySlot(vi), vi.Repository)...)
				if (required.Enabled && policyContainsFlag(masked, required.Name)) || (!required.Enabled && policyContainsFlag(forced, required.Name)) {
					mutable = false
					break
				}
			}
			changes[required.Name] = required.Enabled
		}
		if !mutable || len(changes) == 0 {
			continue
		}
		if !betterVersionCandidate(vi, best) {
			continue
		}
		// Check the whole conjunction before ranking a repair. A change
		// satisfying one requirement can invalidate another on the same flag.
		proposed := cloneBoolMap(current)
		for flag, enabled := range changes {
			proposed[flag] = enabled
		}
		if !versionAtomMatches(node.Atom, constraint, vi, proposed) ||
			vi.RequiredUse != "" && r.checkCandidateRequiredUse(vi, proposed) != nil {
			continue
		}
		best, bestChanges = vi, changes
	}
	if best == nil {
		return nil, nil
	}
	return best, bestChanges
}

// An unsupported dialect cannot be fixed with package.unmask. Use
// only the version from the package identity when explaining this case.
func unsupportedCandidates(node *PkgNode, target *atom.Atom) []string {
	var unknown []string
	for _, v := range node.Versions {
		if v == nil || v.Version == nil || !target.MatchesVersion(v.Version) {
			continue
		}
		if v.EAPI == "" || eapis.Lookup(v.EAPI).Known {
			return nil
		}
		unknown = append(unknown, fmt.Sprintf("%s uses %q", v.Version.Raw, v.EAPI))
	}
	sort.Strings(unknown)
	return unknown
}

func (r *resolver) versionMaskStatus(node *PkgNode, vi *VersionInfo) portage.MaskStatus {
	if node != nil && node.Atom != nil && vi != nil && vi.EAPI != "" && !eapis.Lookup(vi.EAPI).Known {
		return portage.MaskStatus{Masked: true, Source: fmt.Sprintf("unsupported EAPI %q", vi.EAPI), Atom: node.Atom.CP()}
	}
	if r.portageConfig == nil || node == nil || vi == nil || vi.Version == nil {
		return portage.MaskStatus{}
	}
	if r.maskCache == nil {
		r.maskCache = make(map[*VersionInfo]portage.MaskStatus)
	}
	if status, found := r.maskCache[vi]; found {
		return status
	}
	status := r.portageConfig.PackageMaskStatus(node.Atom.CP()+"-"+vi.Version.Raw, policySlot(vi), vi.Repository)
	r.maskCache[vi] = status
	return status
}

func (r *resolver) matchingMaskStatuses(node *PkgNode, constraint *atom.Atom) []string {
	var result []string
	for _, vi := range node.Versions {
		if vi == nil || !versionAtomMatches(node.Atom, constraint, vi, r.candidateUseFlags(node, vi)) {
			continue
		}
		status := r.versionMaskStatus(node, vi)
		if status.Masked && vi.Version != nil {
			result = append(result, node.Atom.CP()+"-"+vi.Version.Raw+" by "+status.Source+" atom "+status.Atom)
		}
	}
	sort.Strings(result)
	return result
}

func (r *resolver) allMatchingVersionsMasked(node *PkgNode, constraint *atom.Atom) bool {
	matched := false
	for _, version := range node.Versions {
		if version == nil || !version.Available || !versionAtomMatches(node.Atom, constraint, version, r.candidateUseFlags(node, version)) {
			continue
		}
		matched = true
		if !r.versionMaskStatus(node, version).Masked {
			return false
		}
	}
	return matched
}

func (r *resolver) keywordAcceptanceHint(node *PkgNode, constraint *atom.Atom) string {
	if r.portageConfig == nil || node == nil || node.Atom == nil || constraint == nil {
		return ""
	}
	arch := r.portageConfig.MakeConf["ARCH"]
	if arch == "" {
		arch = gentooRuntimeArch(runtime.GOARCH)
	}
	unstableKeyword := "~" + arch
	var best *VersionInfo
	for _, candidate := range node.Versions {
		if candidate == nil || candidate.Version == nil || !candidate.Available || candidate.Installed {
			continue
		}
		if !versionAtomMatches(node.Atom, constraint, candidate, r.candidateUseFlags(node, candidate)) {
			continue
		}
		if r.versionMaskStatus(node, candidate).Masked || r.versionKeywordAccepted(node, candidate) {
			continue
		}
		if !slices.Contains(strings.Fields(candidate.Keywords), unstableKeyword) {
			continue
		}
		if betterVersionCandidate(candidate, best) {
			best = candidate
		}
	}
	if best == nil {
		return ""
	}
	cp := node.Atom.CP()
	cpv := cp + "-" + best.Version.Raw
	// Only the caller that verified the complete transaction can recommend
	// keyword edits. One candidate may hide more blocked dependencies.
	return fmt.Sprintf("best matching candidate: %s (blocked by keyword %s)", cpv, unstableKeyword)
}

func (r *resolver) packageUnmaskHint(node *PkgNode, constraint *atom.Atom) string {
	if node == nil || node.Atom == nil || constraint == nil {
		return ""
	}
	var best *VersionInfo
	for _, candidate := range node.Versions {
		if candidate == nil || candidate.Version == nil || !candidate.Available || candidate.Installed ||
			candidate.EAPI != "" && !eapis.Lookup(candidate.EAPI).Known ||
			!versionAtomMatches(node.Atom, constraint, candidate, r.candidateUseFlags(node, candidate)) ||
			!r.versionMaskStatus(node, candidate).Masked || !r.versionKeywordAccepted(node, candidate) {
			continue
		}
		if betterVersionCandidate(candidate, best) {
			best = candidate
		}
	}
	if best == nil {
		return ""
	}
	cp := node.Atom.CP()
	cpv := versionedCP(cp, best)
	return fmt.Sprintf("best matching candidate: %s (blocked by package.mask)\n%s", cpv,
		portageAppendHint("this unmask", "package.unmask", cp, cpv, nil))
}

func versionedCP(cp string, version *VersionInfo) string {
	if version == nil || version.Version == nil {
		return cp
	}
	return cp + "-" + version.Version.Raw
}

func portageAppendHint(description, configName, cp, cpv string, values []string) string {
	packageName := cp
	if slash := strings.LastIndex(packageName, "/"); slash >= 0 {
		packageName = packageName[slash+1:]
	}
	entry := "=" + cpv
	if len(values) > 0 {
		entry += " " + strings.Join(values, " ")
	}
	return fmt.Sprintf("To apply %s:\n  mkdir -p /etc/portage/%s\n  printf '%%s\\n' %s >> /etc/portage/%s/%s",
		description, configName, shellSingleQuote(entry), configName, packageName)
}

func shellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}

// PMS 7.3.4 masks the version before ranking. Use the flag domain
// before overrides so an attempted repair cannot declare a new flag.
func (r *resolver) requiredUseError(node *PkgNode, vi *VersionInfo) error {
	if vi.RequiredUse == "" {
		return nil
	}
	return r.checkCandidateRequiredUse(vi, r.candidateUseFlags(node, vi))
}

func (r *resolver) checkCandidateRequiredUse(vi *VersionInfo, use map[string]bool) error {
	parsed, err := depstring.ParseRequiredUseFor(vi.RequiredUse, r.baseUseByVersion[vi])
	if err != nil {
		return fmt.Errorf("invalid REQUIRED_USE: %w", err)
	}
	if parsed == nil {
		return nil
	}
	return depstring.CheckRequiredUse(parsed, use)
}

func (r *resolver) requiredUseConflict(cp string, node *PkgNode, vi *VersionInfo, err error) string {
	msg := fmt.Sprintf("REQUIRED_USE constraint not satisfied for %s: %v", cp, err)
	if choices := r.requiredUseChoices(node, vi); len(choices) > 0 {
		if len(choices) == 1 {
			msg += "\n" + portageAppendHint("USE settings", "package.use", cp, versionedCP(cp, vi), choices[0])
		}
		detail := ConflictDetail{Kind: "required-use", Package: cp, Slot: vi.Slot, Message: msg}
		for _, changes := range choices {
			detail.Alternatives = append(detail.Alternatives, ConflictAlternative{Kind: "package-use", Package: cp, UseChanges: changes, Summary: "satisfy REQUIRED_USE for " + cp})
		}
		r.conflictDetails = append(r.conflictDetails, detail)
	}
	return msg
}

// Keep several equally small one-flag fixes for the caller to compare
// against the whole graph. Do not multiply the combinatorial fallback.
func (r *resolver) requiredUseChoices(node *PkgNode, version *VersionInfo) [][]string {
	if node == nil || node.Atom == nil || version == nil || strings.TrimSpace(version.RequiredUse) == "" {
		return nil
	}
	current := r.candidateUseFlags(node, version)
	parsed, err := depstring.ParseRequiredUseFor(version.RequiredUse, r.baseUseByVersion[version])
	if err != nil {
		return nil
	}
	flags := requiredUseFlags(parsed)
	if len(flags) == 0 || len(flags) > 18 {
		return nil
	}
	sort.Strings(flags)
	cpv := versionedCP(node.Atom.CP(), version)
	stable := r.versionStableKeyword(cpv, version)
	if r.portageConfig != nil {
		flags = slices.DeleteFunc(flags, func(flag string) bool {
			if current[flag] {
				return r.portageConfig.UseForcedFor(cpv, policySlot(version), version.Repository, flag, stable)
			}
			return r.portageConfig.UseMaskedFor(cpv, policySlot(version), version.Repository, flag, stable)
		})
	}
	return minimalUseChoices(parsed, flags, current)
}

func toggleUseFlags(current map[string]bool, flags []string, selected []int) (map[string]bool, []string) {
	candidate := cloneBoolMap(current)
	var rendered []string
	for _, index := range selected {
		flag := flags[index]
		candidate[flag] = !current[flag]
		if current[flag] {
			flag = "-" + flag
		}
		rendered = append(rendered, flag)
	}
	return candidate, rendered
}

func minimalUseChoices(parsed depstring.DepNode, flags []string, current map[string]bool) [][]string {
	for changeCount := 1; changeCount <= len(flags); changeCount++ {
		var selected []int
		var choices [][]string
		var search func(int)
		search = func(start int) {
			if len(selected) == changeCount {
				candidate, rendered := toggleUseFlags(current, flags, selected)
				if depstring.RequiredUseSatisfied(parsed, candidate) {
					choices = append(choices, rendered)
				}
				return
			}
			for index := start; index <= len(flags)-(changeCount-len(selected)); index++ {
				selected = append(selected, index)
				search(index + 1)
				selected = selected[:len(selected)-1]
				if len(choices) == 4 || changeCount > 1 && len(choices) > 0 {
					return
				}
			}
		}
		search(0)
		if len(choices) > 0 {
			return choices
		}
	}
	return nil
}

func (r *resolver) resolverArch() string {
	if r.portageConfig != nil && r.portageConfig.MakeConf["ARCH"] != "" {
		return r.portageConfig.MakeConf["ARCH"]
	}
	return gentooRuntimeArch(runtime.GOARCH)
}

func requiredUseFlags(node depstring.DepNode) []string {
	seen := make(map[string]bool)
	var visit func(depstring.DepNode)
	visit = func(current depstring.DepNode) {
		switch n := current.(type) {
		case *depstring.Block:
			seen[n.Atom] = true
		case *depstring.AtomDep:
			flag := strings.TrimPrefix(n.Atom, "!")
			if flag != "" {
				seen[flag] = true
			}
		case *depstring.AllOfGroup:
			for _, child := range n.Children {
				visit(child)
			}
		case *depstring.AnyOfGroup:
			for _, child := range n.Children {
				visit(child)
			}
		case *depstring.XorOfGroup:
			for _, child := range n.Children {
				visit(child)
			}
		case *depstring.AtMostOneOfGroup:
			for _, child := range n.Children {
				visit(child)
			}
		case *depstring.UseConditional:
			seen[strings.TrimPrefix(n.Flag, "!")] = true
			for _, child := range n.Children {
				visit(child)
			}
		}
	}
	visit(node)
	result := make([]string, 0, len(seen))
	for flag := range seen {
		if flag != "" {
			result = append(result, flag)
		}
	}
	return result
}

func missingLicenseChoices(expression string, accepted []string, useFlags map[string]bool) []string {
	parsed, err := depstring.ParseLicenseFor(expression, nil)
	if err != nil {
		return nil
	}
	var missing func(depstring.DepNode) ([]string, bool)
	missing = func(current depstring.DepNode) ([]string, bool) {
		switch n := current.(type) {
		case *depstring.AtomDep:
			if LicenseAccepted(n.Atom, accepted) {
				return nil, true
			}
			return []string{n.Atom}, true
		case *depstring.AllOfGroup:
			var result []string
			for _, child := range n.Children {
				choice, ok := missing(child)
				if !ok {
					return nil, false
				}
				result = append(result, choice...)
			}
			return result, true
		case *depstring.AnyOfGroup:
			var best []string
			found := false
			for _, child := range n.Children {
				if depstring.InactiveChoice(child, useFlags) {
					continue
				}
				choice, ok := missing(child)
				if !ok {
					continue
				}
				sort.Strings(choice)
				if !found || len(choice) < len(best) || (len(choice) == len(best) && strings.Join(choice, "\x00") < strings.Join(best, "\x00")) {
					best, found = choice, true
				}
			}
			return best, found
		case *depstring.UseConditional:
			if depstring.InactiveChoice(n, useFlags) {
				return nil, true
			}
			var result []string
			for _, child := range n.Children {
				choice, ok := missing(child)
				if !ok {
					return nil, false
				}
				result = append(result, choice...)
			}
			return result, true
		default:
			return nil, false
		}
	}
	result, ok := missing(parsed)
	if !ok {
		return nil
	}
	sort.Strings(result)
	result = slices.Compact(result)
	withSuggested := append(append([]string(nil), accepted...), result...)
	if !LicenseExpressionAccepted(expression, withSuggested, useFlags) {
		return nil
	}
	return result
}

func (r *resolver) buildResult() (*ResolveResult, error) {
	r.snapshotAllocations()
	install := mapToSlice(r.toInstall)
	r.enrichInstalledActionContext(install)
	if !r.config.UnsortedDisplay {
		install = SortByDeps(install, r.graph)
	}
	// A partial plan can already contain speculative USE changes. Preserve
	// configured values and profile locks for conflict previews too.
	r.decorateActionsForDisplay(install)
	uninstall := mapToSlice(r.toUninstall)
	verification := VerificationIncomplete
	if r.config.NoDeps {
		verification = VerificationSkippedNoDeps
	}
	return &ResolveResult{
		Install:            install,
		Uninstall:          uninstall,
		Conflicts:          r.conflicts,
		Warnings:           r.warnings,
		WarningDiagnostics: append([]WarningDiagnostic(nil), r.warningDiagnostics...),
		DecisionHistory:    append([]BacktrackDecision(nil), r.decisionHistory...),
		BacktrackLevel:     r.config.Backtrack - r.backtrackRemaining,
		Metrics:            r.metrics,
		ConflictDetails:    r.conflictDetails,
		DecisionLedger:     r.buildDecisionLedger(install, uninstall),
		Verification:       verification,
		retryChoices:       r.replayForConflicts(nil),
	}, nil
}

func (r *resolver) enrichInstalledActionContext(actions []PkgAction) {
	if r == nil || r.graph == nil {
		return
	}
	for index := range actions {
		action := &actions[index]
		if action.Atom == nil {
			continue
		}
		node := r.occupantNode(action.Atom.CP(), action.Domain)
		// A package present in ROOT can be entirely absent in BROOT.
		var versions map[string]*VersionInfo
		if node != nil {
			versions = node.Versions
		}
		var selected, sameCPV *VersionInfo
		otherSlot := false
		for _, candidate := range versions {
			if candidate == nil || !candidate.Installed || candidate.Version == nil {
				continue
			}
			if action.Slot != "" && candidate.Slot != action.Slot {
				otherSlot = true
				if action.Atom.Version != nil && candidate.Version.Raw == action.Atom.Version.Raw {
					sameCPV = candidate
				}
				continue
			}
			if selected == nil || candidate.Version.Compare(selected.Version) > 0 {
				selected = candidate
			}
		}
		if action.Action != "uninstall" && action.Atom.Version != nil {
			action.Action = mergeAction(action.Atom.Version, selected)
		}
		if sameCPV != nil && action.Action != "uninstall" {
			if selected == nil {
				selected = sameCPV
				action.Action = "reinstall"
			} else {
				action.AlsoReplacesSlot = sameCPV.Slot
				action.Action = "update"
			}
		}
		action.NewSlot = action.Action == "install" && selected == nil && otherSlot
		if selected == nil {
			continue
		}
		action.InstalledPhaseEnvABI = selected.InstalledPhaseEnvABI
		action.InstalledVersion = selected.Version.Raw
		action.InstalledSlot = selected.Slot
		action.InstalledSubslot = selected.Subslot
		action.InstalledRepository = selected.Repository
		action.InstalledUseFlags = cloneBoolMap(selected.InstalledUseFlags)
		action.InstalledIUseFlags = cloneBoolMap(selected.InstalledIUseFlags)
	}
}

func mapToSlice(m map[string]*PkgAction) []PkgAction {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	selected := make(map[string]*PkgAction, len(keys))
	order := make([]string, 0, len(keys))
	for _, key := range keys {
		action := m[key]
		identity := actionIdentity(action)
		if existing, found := selected[identity]; found {
			if existing.Repository == "" && action.Repository != "" {
				selected[identity] = action
			}
			continue
		}
		selected[identity] = action
		order = append(order, identity)
	}
	result := make([]PkgAction, 0, len(order))
	for _, identity := range order {
		result = append(result, *selected[identity])
	}
	return result
}

func actionIdentity(action *PkgAction) string {
	if action == nil || action.Atom == nil {
		return "<nil>"
	}
	version := ""
	if action.Atom.Version != nil {
		version = action.Atom.Version.Raw
	}
	slot := action.Slot
	if slot == "" {
		slot = action.Atom.Slot
	}
	return strings.Join([]string{action.Action, action.Atom.CP(), version, slot, string(normalizedActionDomain(action.Domain))}, "|")
}

// Depclean finds packages that can be safely removed because they are not
// in the world set or the dependency tree of world packages.
func Depclean(g *DepGraph, worldSet *WorldSet) ([]PkgAction, error) {
	if g == nil {
		return nil, fmt.Errorf("resolve: no package list provided for dependency cleanup (internal error)")
	}

	keepers := make(map[string]bool)

	if worldSet != nil {
		for _, entry := range worldSet.Entries {
			a, err := atom.Parse(entry)
			if err != nil {
				continue
			}
			cp := a.CP()
			keepers[cp] = true
		}
	}

	queue := make([]string, 0, len(keepers))
	for cp := range keepers {
		queue = append(queue, cp)
	}

	for len(queue) > 0 {
		cp := queue[0]
		queue = queue[1:]

		node, ok := g.Packages[cp]
		if !ok {
			continue
		}

		for _, edge := range node.Deps {
			if edge.Block {
				continue
			}

			if len(edge.AnyOf) > 0 {
				for _, opt := range edge.AnyOf {
					if !opt.Block && opt.Atom != nil {
						depCP := opt.Atom.CP()
						if !keepers[depCP] {
							keepers[depCP] = true
							queue = append(queue, depCP)
						}
					}
				}
				continue
			}

			if edge.To == nil {
				continue
			}

			depCP := edge.To.Atom.CP()
			if !keepers[depCP] {
				keepers[depCP] = true
				queue = append(queue, depCP)
			}
		}
	}

	var removals []PkgAction
	for cp, node := range g.Packages {
		if keepers[cp] {
			continue
		}
		if !node.Installed {
			continue
		}
		installed := node.GetInstalledVersion()
		if installed == nil {
			continue
		}
		removals = append(removals, PkgAction{
			Atom:    bestVersionAtom(node.Atom, installed),
			Action:  "uninstall",
			Reason:  "orphaned dependency",
			Slot:    installed.Slot,
			Subslot: installed.Subslot,
		})
	}

	return removals, nil
}

// Prune finds old versions of installed packages that can be removed,
// keeping only the newest version in each slot.
func Prune(g *DepGraph) ([]PkgAction, error) {
	if g == nil {
		return nil, fmt.Errorf("resolve: no package list provided for pruning (internal error)")
	}

	var removals []PkgAction

	for cp, node := range g.Packages {
		slotVersions := make(map[string][]*VersionInfo)
		for _, vi := range node.Versions {
			if vi == nil || !vi.Installed {
				continue
			}
			slotVersions[vi.Slot] = append(slotVersions[vi.Slot], vi)
		}

		for slot, versions := range slotVersions {
			if len(versions) <= 1 {
				continue
			}

			newest := versions[0]
			for _, vi := range versions[1:] {
				if vi.Version != nil && newest.Version != nil && vi.Version.Compare(newest.Version) > 0 {
					newest = vi
				}
			}

			for _, vi := range versions {
				if vi == newest {
					continue
				}
				removals = append(removals, PkgAction{
					Atom:    bestVersionAtom(node.Atom, vi),
					Action:  "uninstall",
					Reason:  fmt.Sprintf("pruning old version, keeping %s-%s", cp, newest.Version.Raw),
					Slot:    slot,
					Subslot: vi.Subslot,
				})
			}
		}
	}

	return removals, nil
}

// CheckRequiredUse validates that the given USE flags satisfy a REQUIRED_USE
// constraint string. REQUIRED_USE uses the same syntax as depstrings
// (|| for any-of, use? conditionals). Returns nil if valid, or an error
// describing what failed.
func CheckRequiredUse(requiredUse string, useFlags map[string]bool) error {
	if requiredUse == "" {
		return nil
	}

	node, err := depstring.ParseRequiredUse(requiredUse)
	if err != nil {
		return fmt.Errorf("resolve: invalid REQUIRED_USE constraint in package: %w", err)
	}
	if node == nil {
		return nil
	}

	return depstring.CheckRequiredUse(node, useFlags)
}

// LicenseAccepted checks if the given license string is accepted according to
// the ACCEPT_LICENSE configuration. Rules:
//   - * means all licenses accepted
//   - -* means reject all (unless explicitly listed)
//   - @EULA group means EULA licenses
//   - -@EULA means reject EULA licenses
//   - Individual license names are added to the accept set
func LicenseAccepted(license string, acceptLicenses []string) bool {
	if len(acceptLicenses) == 0 {
		return true
	}
	acceptAll := false
	eulaAllowed := false
	explicit := make(map[string]bool)
	for _, change := range acceptLicenses {
		switch {
		case change == "*":
			acceptAll = true
		case change == "-*":
			acceptAll = false
			eulaAllowed = false
			clear(explicit)
		case change == "@EULA":
			eulaAllowed = true
		case change == "-@EULA":
			eulaAllowed = false
		case strings.HasPrefix(change, "-"):
			explicit[strings.TrimPrefix(change, "-")] = false
		default:
			explicit[change] = true
		}
	}
	for _, candidate := range strings.Fields(license) {
		if accepted, found := explicit[candidate]; found {
			if accepted {
				return true
			}
			continue
		}
		if strings.Contains(strings.ToUpper(candidate), "EULA") {
			if eulaAllowed {
				return true
			}
			continue
		}
		if acceptAll {
			return true
		}
	}
	return false
}

// LicenseExpressionAccepted evaluates the boolean structure of LICENSE.
// Whitespace is conjunction, || groups are alternatives, and USE conditionals
// include their body only when active for the selected package version.
func LicenseExpressionAccepted(expression string, acceptLicenses []string, useFlags map[string]bool) bool {
	if strings.TrimSpace(expression) == "" {
		return true
	}
	node, err := depstring.ParseLicenseFor(expression, nil)
	if err != nil {
		return false
	}
	var accepted func(depstring.DepNode) bool
	accepted = func(current depstring.DepNode) bool {
		switch n := current.(type) {
		case *depstring.AtomDep:
			return LicenseAccepted(n.Atom, acceptLicenses)
		case *depstring.AllOfGroup:
			for _, child := range n.Children {
				if !accepted(child) {
					return false
				}
			}
			return true
		case *depstring.AnyOfGroup:
			for _, child := range n.Children {
				if depstring.InactiveChoice(child, useFlags) {
					continue
				}
				if accepted(child) {
					return true
				}
			}
			return false
		case *depstring.UseConditional:
			if depstring.InactiveChoice(n, useFlags) {
				return true
			}
			for _, child := range n.Children {
				if !accepted(child) {
					return false
				}
			}
			return true
		default:
			return false
		}
	}
	return accepted(node)
}

// ---------------------------------------------------------------------------
// Resume support (--resume / --skipfirst)
// ---------------------------------------------------------------------------

// ResumePackage represents a single package entry in the resume file.
type ResumePackage struct {
	CPV       string `json:"cpv"`
	Atom      string `json:"atom"`
	Completed bool   `json:"completed"`
	// Set after payload sync, before journal commit. A crash can leave
	// either a rollback or a committed package with unfinished hooks.
	Finalizing bool `json:"finalizing,omitempty"`
}

// ResumeState represents the full resume file contents.
type ResumeState struct {
	Packages        []ResumePackage `json:"packages"`
	WorldSelections []string        `json:"world_selections,omitempty"`
	Options         *ResumeOptions  `json:"options,omitempty"`
}

// ResumePath is the default filesystem location for the resume file.
const ResumePath = "/var/tmp/arise/resume"

var resumeLocks sync.Map

func resumeMutex(path string) *sync.Mutex {
	lock, _ := resumeLocks.LoadOrStore(filepath.Clean(path), &sync.Mutex{})
	return lock.(*sync.Mutex)
}

func withResumeLock(path string, update func() error) (returnErr error) {
	local := resumeMutex(path)
	local.Lock()
	defer local.Unlock()
	lock, err := oplock.AcquirePath(path)
	if err != nil {
		return err
	}
	defer func() {
		returnErr = errors.Join(returnErr, lock.Release())
	}()
	return update()
}

// SaveResume saves the current resolution state for --resume support.
func SaveResume(path string, result *ResolveResult) error {
	return SaveResumeWithWorldSelections(path, result, nil)
}

// SaveResumeWithWorldSelections retains the user's original favorites, rather
// than promoting every dependency in the executor checkpoint to world.
func SaveResumeWithWorldSelections(path string, result *ResolveResult, selections []string) error {
	return SaveResumeWithOptions(path, result, selections, nil)
}

// SaveResumeWithOptions publishes progress, original favorites, and options in one checkpoint.
func SaveResumeWithOptions(path string, result *ResolveResult, selections []string, options *ResumeOptions) error {
	if result == nil {
		return nil
	}
	state := ResumeState{
		Packages:        make([]ResumePackage, 0, len(result.Install)),
		WorldSelections: append([]string(nil), selections...),
		Options:         options,
	}
	if err := validateResumeOptions(options); err != nil {
		return err
	}
	if err := validateResumeWorldSelections(state.WorldSelections); err != nil {
		return err
	}
	seen := make(map[string]bool, len(result.Install))
	for _, a := range result.Install {
		if a.Atom == nil {
			return fmt.Errorf("resolve: could not save build progress for --resume: invalid install action")
		}
		if seen[a.Atom.String()] {
			return fmt.Errorf("resolve: could not save build progress for --resume: duplicate atom %q", a.Atom.String())
		}
		seen[a.Atom.String()] = true
		cpv := a.Atom.CP()
		if a.Atom.Version != nil && a.Atom.Version.Raw != "" {
			cpv += "-" + a.Atom.Version.Raw
		} else if a.Slot != "" {
			cpv += ":" + a.Slot
		}
		state.Packages = append(state.Packages, ResumePackage{
			CPV:       cpv,
			Atom:      a.Atom.String(),
			Completed: false,
		})
	}
	err := withResumeLock(path, func() error {
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		return writeResumeState(path, state)
	})
	if err != nil {
		return fmt.Errorf("resolve: could not save build progress for --resume: %w", err)
	}
	return nil
}

func readResumeState(path string) (ResumeState, error) {
	f, err := os.Open(path)
	if err != nil {
		return ResumeState{}, err
	}
	defer f.Close()
	return decodeResumeState(f)
}

// InspectResume uses the normal checkpoint rules without reopening a path
// that a mounted root could redirect outside the target.
func InspectResume(reader io.Reader) (int, error) {
	state, err := decodeResumeState(reader)
	if err != nil {
		return 0, err
	}
	if err := state.checkReplay(); err != nil {
		return 0, err
	}
	remaining := 0
	for _, p := range state.Packages {
		if !p.Completed {
			remaining++
		}
	}
	return remaining, nil
}

func decodeResumeState(f io.Reader) (ResumeState, error) {
	decoder := json.NewDecoder(f)
	decoder.DisallowUnknownFields()
	var state ResumeState
	if err := decoder.Decode(&state); err != nil {
		return ResumeState{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return ResumeState{}, fmt.Errorf("multiple JSON values")
		}
		return ResumeState{}, err
	}
	if state.Packages == nil {
		return ResumeState{}, fmt.Errorf("missing packages")
	}
	if err := validateResumeWorldSelections(state.WorldSelections); err != nil {
		return ResumeState{}, err
	}
	if err := validateResumeOptions(state.Options); err != nil {
		return ResumeState{}, err
	}
	seen := make(map[string]bool, len(state.Packages))
	for index, pkg := range state.Packages {
		if strings.TrimSpace(pkg.Atom) == "" {
			return ResumeState{}, fmt.Errorf("package %d has empty atom", index+1)
		}
		if pkg.Completed && pkg.Finalizing {
			return ResumeState{}, fmt.Errorf("package %q is both completed and finalizing", pkg.Atom)
		}
		if seen[pkg.Atom] {
			return ResumeState{}, fmt.Errorf("duplicate atom %q", pkg.Atom)
		}
		seen[pkg.Atom] = true
	}
	return state, nil
}

// ErrResumeFinalizing prevents replay of an install whose commit or hooks
// may have finished without the executor recording their outcome.
var ErrResumeFinalizing = errors.New("package finalization could not be confirmed")

func (s ResumeState) checkReplay() error {
	for _, pkg := range s.Packages {
		if pkg.Finalizing {
			return fmt.Errorf("%w for %q. Preserve the checkpoint, check 'arise recover status' and inspect the installed package before planning a new transaction", ErrResumeFinalizing, pkg.Atom)
		}
	}
	return nil
}

// LoadResume loads a previous resume state.
func LoadResume(path string) ([]string, error) {
	remaining, _, err := LoadResumeWithWorldSelections(path)
	return remaining, err
}

// LoadResumeWithWorldSelections reads package progress and original favorites
// from the same checkpoint. Legacy records have no favorites to invent.
func LoadResumeWithWorldSelections(path string) ([]string, []string, error) {
	remaining, selections, _, err := LoadResumeSnapshot(path)
	return remaining, selections, err
}

// LoadResumeSnapshot binds a resume request to one coherent checkpoint read.
// Callers verify the digest after reserving the checkpoint for execution.
func LoadResumeSnapshot(path string) ([]string, []string, string, error) {
	remaining, selections, digest, _, err := LoadResumeOptionsSnapshot(path)
	return remaining, selections, digest, err
}

// LoadResumeOptionsSnapshot includes the options in the digest for the atomic checkpoint read.
func LoadResumeOptionsSnapshot(path string) ([]string, []string, string, *ResumeOptions, error) {
	state, err := readResumeState(path)
	if err != nil {
		return nil, nil, "", nil, fmt.Errorf("resolve: could not load saved build progress: %w", err)
	}
	if err := state.checkReplay(); err != nil {
		return nil, nil, "", nil, err
	}
	var result []string
	for _, p := range state.Packages {
		if !p.Completed {
			result = append(result, p.Atom)
		}
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return nil, nil, "", nil, err
	}
	digest := sha256.Sum256(encoded)
	return result, append([]string(nil), state.WorldSelections...), hex.EncodeToString(digest[:]), state.Options, nil
}

func validateResumeWorldSelections(selections []string) error {
	seen := make(map[string]bool, len(selections))
	for _, selection := range selections {
		parsed, err := atom.ParsePackageAtom(selection)
		if err != nil || parsed.CP() != selection || seen[selection] {
			return fmt.Errorf("resolve: invalid saved world selection %q", selection)
		}
		seen[selection] = true
	}
	return nil
}

// BeginResumeCommit must succeed before a journal may commit. Older
// checkpoint readers reject the extra field instead of replaying the atom.
func BeginResumeCommit(path, target string) error {
	return updateResumePackage(path, target, true)
}

// MarkResumeComplete records the outcome after post-commit hooks return.
func MarkResumeComplete(path, target string) error {
	return updateResumePackage(path, target, false)
}

func updateResumePackage(path, target string, finalizing bool) error {
	err := withResumeLock(path, func() error {
		state, err := readResumeState(path)
		if os.IsNotExist(err) && !finalizing {
			return nil
		}
		if err != nil {
			return err
		}
		for i := range state.Packages {
			p := &state.Packages[i]
			if p.Atom != target {
				continue
			}
			if finalizing && (p.Completed || p.Finalizing) {
				return fmt.Errorf("cannot start a second commit for %q", target)
			}
			p.Finalizing, p.Completed = finalizing, !finalizing
			return writeResumeState(path, state)
		}
		return fmt.Errorf("atom %q is absent from resume state", target)
	})
	if err != nil {
		return fmt.Errorf("resolve: could not update build progress record: %w", err)
	}
	return nil
}

// SkipFirstResume removes the first uncompleted entry from the resume file.
func SkipFirstResume(path string) error {
	err := withResumeLock(path, func() error {
		state, err := readResumeState(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := state.checkReplay(); err != nil {
			return err
		}
		for i := range state.Packages {
			if !state.Packages[i].Completed {
				state.Packages[i].Completed = true
				break
			}
		}
		return writeResumeState(path, state)
	})
	if err != nil {
		return fmt.Errorf("resolve: could not skip first item in saved build list: %w", err)
	}
	return nil
}

// RemoveCompletedResume atomically retires an executor checkpoint only when
// every recorded action is complete. Staged recovery drivers use this at the
// boundary between package execution and their own validation stages.
func RemoveCompletedResume(path string) error {
	err := withResumeLock(path, func() error {
		state, err := readResumeState(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, pkg := range state.Packages {
			if !pkg.Completed {
				return fmt.Errorf("saved build progress still contains incomplete package %s", pkg.Atom)
			}
		}
		if err := systemResumeIO.remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		directory, err := systemResumeIO.openDir(filepath.Dir(path))
		if err != nil {
			return err
		}
		if err := directory.Sync(); err != nil {
			directory.Close()
			return err
		}
		return directory.Close()
	})
	if err != nil {
		return fmt.Errorf("resolve: could not retire completed build progress: %w", err)
	}
	return nil
}

func writeResumeState(path string, state ResumeState) error {
	return writeResumeStateWithIO(path, state, systemResumeIO)
}

type resumeFile interface {
	io.Writer
	Name() string
	Chmod(os.FileMode) error
	Sync() error
	Close() error
}

type resumeDirectory interface {
	Sync() error
	Close() error
}

type resumeIO struct {
	createTemp func(string, string) (resumeFile, error)
	rename     func(string, string) error
	openDir    func(string) (resumeDirectory, error)
	remove     func(string) error
}

var systemResumeIO = resumeIO{
	createTemp: func(directory, pattern string) (resumeFile, error) {
		return os.CreateTemp(directory, pattern)
	},
	rename: os.Rename,
	openDir: func(path string) (resumeDirectory, error) {
		return os.Open(path)
	},
	remove: os.Remove,
}

func writeResumeStateWithIO(path string, state ResumeState, operations resumeIO) error {
	directory := filepath.Dir(path)
	temporary, err := operations.createTemp(directory, ".resume-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer operations.remove(temporaryPath)
	if err := temporary.Chmod(0o644); err != nil {
		temporary.Close()
		return err
	}
	encoder := json.NewEncoder(temporary)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(state); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := operations.rename(temporaryPath, path); err != nil {
		return err
	}
	dir, err := operations.openDir(directory)
	if err != nil {
		return err
	}
	if err := dir.Sync(); err != nil {
		dir.Close()
		return err
	}
	return dir.Close()
}

// ---------------------------------------------------------------------------
// Changed deps detection (--changed-deps)
// ---------------------------------------------------------------------------

// depsChanged compares the dependency metadata recorded at install time with
// the selected repository candidate using the installed USE state.
func depsChanged(installedVer, availableVer *VersionInfo, includeBuild bool) bool {
	if installedVer == nil || availableVer == nil {
		return false
	}
	old := installedVer.installedDependencyFields()
	current := availableVer.recipeDependencyFields()
	if !includeBuild {
		// Ignore DEPEND and BDEPEND. IDEPEND still matters at installation.
		old[0], old[2] = current[0], current[2]
	}
	for i, raw := range old {
		changed, err := depstring.Changed(raw, current[i], installedFlags(installedVer))
		// Never treat unparseable, differing records as equivalent.
		if err != nil || changed {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Tree display (--tree)
// ---------------------------------------------------------------------------

// Interactive reports an active PROPERTIES token for the chosen USE state.
// Malformed metadata is diagnosed during validation, never by the renderer.
func (a PkgAction) Interactive() bool {
	if !strings.Contains(a.Properties, "interactive") {
		return false
	}
	properties, err := depstring.EvaluatePolicyExpression(a.Properties, a.UseFlags)
	return err == nil && slices.Contains(properties, "interactive")
}

// FormatTree formats the dependency tree for display when --tree is set.
func FormatTree(actions []PkgAction, graph *DepGraph) string {
	if len(actions) == 0 {
		return ""
	}
	roots := findRoots(actions, graph)
	plan := make(map[string]PkgAction, len(actions))
	for _, action := range actions {
		if action.Atom != nil {
			plan[action.Atom.CP()] = action
		}
	}
	seen := make(map[string]bool)
	var buf strings.Builder
	for _, root := range roots {
		formatTreeRecurse(&buf, root, graph, plan, 0, seen)
	}
	return buf.String()
}

func findRoots(actions []PkgAction, graph *DepGraph) []*PkgNode {
	// a root is a package in the install list that is not a dep of any other
	// package in the install list
	inPlan := make(map[string]bool)
	for _, a := range actions {
		if a.Atom != nil {
			inPlan[a.Atom.CP()] = true
		}
	}
	isDep := make(map[string]bool)
	for _, a := range actions {
		if a.Atom == nil {
			continue
		}
		node := graph.Packages[a.Atom.CP()]
		if node == nil {
			continue
		}
		for _, edge := range node.Deps {
			if edge.Block {
				continue
			}
			if edge.To != nil && inPlan[edge.To.Atom.CP()] {
				isDep[edge.To.Atom.CP()] = true
			}
			for _, opt := range edge.AnyOf {
				if !opt.Block && opt.Atom != nil && inPlan[opt.Atom.CP()] {
					isDep[opt.Atom.CP()] = true
				}
			}
		}
	}
	var roots []*PkgNode
	for _, a := range actions {
		if a.Atom != nil && !isDep[a.Atom.CP()] {
			node := graph.Packages[a.Atom.CP()]
			if node != nil {
				roots = append(roots, node)
			}
		}
	}
	if len(roots) == 0 && len(actions) > 0 {
		// fallback: use the first action's node
		node := graph.Packages[actions[0].Atom.CP()]
		if node != nil {
			roots = append(roots, node)
		}
	}
	return roots
}

func formatTreeRecurse(buf *strings.Builder, node *PkgNode, graph *DepGraph, plan map[string]PkgAction, depth int, seen map[string]bool) {
	cp := node.Atom.CP()
	action, planned := plan[cp]
	if seen[cp] || !planned {
		return
	}
	seen[cp] = true

	indent := ""
	if depth > 0 {
		indent = strings.Repeat(" ", depth*2)
	}

	status := "N     "
	switch action.Action {
	case "install":
		if action.NewSlot {
			status = "NS    "
		}
	case "reinstall":
		status = " R    "
	case "update":
		status = "   U  "
	}
	marker := " "
	if action.Interactive() {
		marker = "I"
	}
	actionLabel := "[ebuild " + marker + status + "]"
	atomString := cp
	if action.Atom != nil {
		atomString = action.Atom.String()
	}
	buf.WriteString(fmt.Sprintf("%s%-15s %s\n", indent, actionLabel, atomString))

	for _, edge := range node.Deps {
		if edge.Block {
			continue
		}
		if len(edge.AnyOf) > 0 {
			for _, opt := range edge.AnyOf {
				if !opt.Block && opt.Atom != nil {
					depNode := graph.Packages[opt.Atom.CP()]
					if depNode != nil {
						formatTreeRecurse(buf, depNode, graph, plan, depth+1, seen)
					}
				}
			}
			continue
		}
		if edge.To != nil {
			formatTreeRecurse(buf, edge.To, graph, plan, depth+1, seen)
		}
	}
}

// ---------------------------------------------------------------------------
// Auto-unmask / auto-accept-license (--autounmask-write)
// ---------------------------------------------------------------------------

// AutoUnmask generates package.unmask entries for masked packages that blocked
// resolution. It writes one file per package under portageConfigRoot/package.unmask/.
func AutoUnmask(conflicts []string, portageConfigRoot string) error {
	unmaskDir := filepath.Join(portageConfigRoot, "package.unmask")
	written := make(map[string]bool)
	for _, c := range conflicts {
		if !strings.HasPrefix(c, "package masked: ") {
			continue
		}
		cp := strings.TrimPrefix(c, "package masked: ")
		cp = strings.TrimSpace(cp)
		if cp == "" || written[cp] {
			continue
		}
		written[cp] = true

		if err := os.MkdirAll(unmaskDir, 0755); err != nil {
			return fmt.Errorf("resolve: could not automatically unmask package: %w", err)
		}
		fileName := strings.ReplaceAll(cp, "/", "_")
		path := filepath.Join(unmaskDir, fileName)
		if err := os.WriteFile(path, []byte(cp+"\n"), 0644); err != nil {
			return fmt.Errorf("resolve: could not write auto-unmask entry to %s: %w", path, err)
		}
	}
	return nil
}

// AutoUseChanges writes dependency-required USE adjustments in Portage's
// package.use format. Directory-style configuration is preferred for a new
// path; an existing regular package.use file is appended without replacing
// user configuration.
func AutoUseChanges(conflicts []string, portageConfigRoot string) error {
	changes := make(map[string]map[string]bool)
	const prefix = "USE changes are necessary to proceed: "
	for _, conflict := range conflicts {
		rest, ok := strings.CutPrefix(conflict, prefix)
		if !ok {
			continue
		}
		rest, _, _ = strings.Cut(rest, "\n")
		fields := strings.Fields(rest)
		if len(fields) < 2 || !strings.Contains(fields[0], "/") {
			continue
		}
		if changes[fields[0]] == nil {
			changes[fields[0]] = make(map[string]bool)
		}
		for _, flag := range fields[1:] {
			changes[fields[0]][flag] = true
		}
	}
	if len(changes) == 0 {
		return nil
	}
	packageUse := filepath.Join(portageConfigRoot, "package.use")
	outputPath := packageUse
	info, err := os.Stat(packageUse)
	if os.IsNotExist(err) {
		if err := os.MkdirAll(packageUse, 0755); err != nil {
			return fmt.Errorf("resolve: create package.use directory: %w", err)
		}
		outputPath = filepath.Join(packageUse, "arise")
	} else if err != nil {
		return fmt.Errorf("resolve: inspect package.use: %w", err)
	} else if info.IsDir() {
		outputPath = filepath.Join(packageUse, "arise")
	}

	var cps []string
	for cp := range changes {
		cps = append(cps, cp)
	}
	sort.Strings(cps)
	var lines []string
	for _, cp := range cps {
		var flags []string
		for flag := range changes[cp] {
			flags = append(flags, flag)
		}
		sort.Strings(flags)
		lines = append(lines, cp+" "+strings.Join(flags, " "))
	}
	existing, _ := os.ReadFile(outputPath)
	var additions []string
	text := string(existing)
	for _, line := range lines {
		if !strings.Contains("\n"+text+"\n", "\n"+line+"\n") {
			additions = append(additions, line)
		}
	}
	if len(additions) == 0 {
		return nil
	}
	file, err := os.OpenFile(outputPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("resolve: write package.use changes: %w", err)
	}
	defer file.Close()
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		if _, err := file.WriteString("\n"); err != nil {
			return err
		}
	}
	_, err = file.WriteString(strings.Join(additions, "\n") + "\n")
	return err
}

// AutoAcceptLicense generates package.license entries for unaccepted licenses
// that blocked resolution. It writes one file per package under
// portageConfigRoot/package.license/.
func AutoAcceptLicense(conflicts []string, portageConfigRoot string) error {
	licenseDir := filepath.Join(portageConfigRoot, "package.license")
	written := make(map[string]bool)
	for _, c := range conflicts {
		// Conflict format: "license <LICENSE> not accepted for <cp>"
		rest, ok := strings.CutPrefix(c, "license ")
		if !ok {
			continue
		}
		idx := strings.Index(rest, " not accepted for ")
		if idx < 0 {
			continue
		}
		licenseName := rest[:idx]
		cp := rest[idx+len(" not accepted for "):]
		cp, _, _ = strings.Cut(cp, "\n")

		cp = strings.TrimSpace(cp)
		licenseName = strings.TrimSpace(licenseName)
		if cp == "" || licenseName == "" || written[cp] {
			continue
		}
		written[cp] = true

		if err := os.MkdirAll(licenseDir, 0755); err != nil {
			return fmt.Errorf("resolve: could not automatically accept license: %w", err)
		}
		fileName := strings.ReplaceAll(cp, "/", "_")
		path := filepath.Join(licenseDir, fileName)
		if err := os.WriteFile(path, []byte(cp+" "+licenseName+"\n"), 0644); err != nil {
			return fmt.Errorf("resolve: could not write auto-accept-license entry to %s: %w", path, err)
		}
	}
	return nil
}
