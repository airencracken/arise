// Package planvalidate independently applies package plans to frozen installed
// state and validates the result without invoking resolver policy.
package planvalidate

import "sort"

const SchemaVersion = 1

const MaxViolationRecords = 256

type MetadataAuthority string

const (
	AuthorityVDB       MetadataAuthority = "vdb"
	AuthorityMD5Cache  MetadataAuthority = "md5-cache"
	AuthorityEvaluated MetadataAuthority = "evaluated"
)

type Fixture struct {
	Schema    int                  `json:"schema"`
	Request   Request              `json:"request"`
	Installed []Package            `json:"installed"`
	Available []Package            `json:"available"`
	Domains   map[string][]Package `json:"domains,omitempty"`
	// RootAliases identifies individual domains using the final ROOT state
	// when the other domain has a separate installed snapshot.
	RootAliases []string `json:"root_aliases,omitempty"`
	// DomainsAliasToRoot denotes the native case where both domains use ROOT.
	DomainsAliasToRoot bool   `json:"domains_alias_to_root,omitempty"`
	Policy             Policy `json:"policy,omitempty"`
}

const (
	DomainRoot     = "root"
	DomainSysroot  = "sysroot"
	DomainSysroot7 = "sysroot7"
	DomainBroot    = "broot"
)

type Policy struct {
	AcceptedKeywords []string            `json:"accepted_keywords,omitempty"`
	AcceptedLicenses []string            `json:"accepted_licenses,omitempty"`
	SupportedEAPIs   []string            `json:"supported_eapis,omitempty"`
	LicenseGroups    map[string][]string `json:"license_groups,omitempty"`
}

type Request struct {
	BuildOnly       bool     `json:"build_only,omitempty"`
	Operation       string   `json:"operation"`
	Targets         []string `json:"targets"`
	OriginalTargets []string `json:"original_targets,omitempty"`
	PartialMode     string   `json:"partial_mode,omitempty"`
	// "portage" permits circular runtime deferrals beyond EAPI 7, and a
	// provider replaced before its old consumer when the plan orders both.
	// An empty value or "pms" applies every PMS ordering rule.
	Strictness string `json:"strictness,omitempty"`
}

func (r Request) portageOrder() bool { return r.Strictness == "portage" }

type Package struct {
	NoRemovalHooks bool              `json:"no_removal_hooks,omitempty"`
	CPV            string            `json:"cpv"`
	Slot           string            `json:"slot"`
	Subslot        string            `json:"subslot,omitempty"`
	Repository     string            `json:"repository"`
	Authority      MetadataAuthority `json:"metadata_authority"`
	MergeType      string            `json:"merge_type,omitempty"`
	Use            map[string]bool   `json:"use,omitempty"`
	// IUse holds the effective declarations when known. An empty map
	// must survive JSON independently of a missing legacy field.
	IUse               map[string]bool   `json:"iuse,omitzero"`
	IUseEffectiveKnown bool              `json:"iuse_effective_known,omitempty"`
	Dependencies       map[string]string `json:"dependencies,omitempty"`
	RequiredUse        string            `json:"required_use,omitempty"`
	EAPI               string            `json:"eapi,omitempty"`
	Keywords           []string          `json:"keywords,omitempty"`
	License            string            `json:"license,omitempty"`
	Masked             bool              `json:"masked,omitempty"`
	Policy             PackagePolicy     `json:"policy,omitempty"`
}

type PackagePolicy struct {
	BaseKeyword    string   `json:"base_keyword,omitempty"`
	KeywordChanges []string `json:"keyword_changes,omitempty"`
	LicenseChanges []string `json:"license_changes,omitempty"`
	Masked         bool     `json:"masked,omitempty"`
	MaskAtom       string   `json:"mask_atom,omitempty"`
	MaskSource     string   `json:"mask_source,omitempty"`
}

type Plan struct {
	Schema    int            `json:"schema"`
	Actions   []Action       `json:"actions"`
	Decisions DecisionLedger `json:"decisions"`
}

type DecisionLedger struct {
	Records        []DecisionRecord `json:"records"`
	Truncated      bool             `json:"truncated"`
	OmittedRecords int              `json:"omitted_records"`
	EncodedBytes   int              `json:"encoded_bytes"`
}

type DecisionRecord struct {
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

type Action struct {
	ID                  string   `json:"id,omitempty"`
	Kind                string   `json:"kind"`
	Package             Package  `json:"package"`
	AlsoReplacesSlot    string   `json:"also_replaces_slot,omitempty"`
	Replaces            string   `json:"replaces,omitempty"`
	Prerequisites       []string `json:"prerequisites,omitempty"`
	RemovalBefore       []string `json:"removal_before,omitempty"`
	BeforeBuildRemovals []string `json:"before_build_removals,omitempty"`
}

type State struct {
	Packages []Package `json:"packages"`
}

type Violation struct {
	DependencyClass string `json:"dependency_class,omitempty"`
	Kind            string `json:"kind"`
	Package         string `json:"package,omitempty"`
	Requirement     string `json:"requirement,omitempty"`
	RequiredBy      string `json:"required_by,omitempty"`
	Message         string `json:"message"`
}

type ApplicationResult struct {
	State             State       `json:"state"`
	Violations        []Violation `json:"violations"`
	Truncated         bool        `json:"truncated"`
	OmittedViolations int         `json:"omitted_violations"`
}

type ValidationResult struct {
	Valid             bool        `json:"valid"`
	Violations        []Violation `json:"violations"`
	Truncated         bool        `json:"truncated"`
	OmittedViolations int         `json:"omitted_violations"`
	PreExisting       int         `json:"pre_existing_violations,omitempty"`
}

func packageIdentity(pkg Package) string {
	return pkg.CPV + ":" + pkg.Slot + "::" + pkg.Repository
}

func clonePackage(pkg Package) Package {
	cloned := pkg
	if pkg.Use != nil {
		cloned.Use = make(map[string]bool, len(pkg.Use))
		for name, enabled := range pkg.Use {
			cloned.Use[name] = enabled
		}
	}
	if pkg.IUse != nil {
		cloned.IUse = make(map[string]bool, len(pkg.IUse))
		for name, declared := range pkg.IUse {
			cloned.IUse[name] = declared
		}
	}
	if pkg.Dependencies != nil {
		cloned.Dependencies = make(map[string]string, len(pkg.Dependencies))
		for class, expression := range pkg.Dependencies {
			cloned.Dependencies[class] = expression
		}
	}
	cloned.Keywords = append([]string(nil), pkg.Keywords...)
	cloned.Policy.KeywordChanges = append([]string(nil), pkg.Policy.KeywordChanges...)
	cloned.Policy.LicenseChanges = append([]string(nil), pkg.Policy.LicenseChanges...)
	return cloned
}

func canonicalState(packages []Package) State {
	result := make([]Package, len(packages))
	for i := range packages {
		result[i] = clonePackage(packages[i])
	}
	sort.Slice(result, func(i, j int) bool {
		return packageIdentity(result[i]) < packageIdentity(result[j])
	})
	if result == nil {
		result = []Package{}
	}
	return State{Packages: result}
}
