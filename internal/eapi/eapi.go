// Package eapi describes recognized PMS dialects. EAPI names are opaque
// strings, never ordered numbers (PMS 2.1).
package eapi

// Features includes historical metadata and profile dialects needed to
// inspect installed state. Only Executable dialects have phase workers.
type Features struct {
	Known, Executable, PackageProvided            bool
	SlotDependencies, IUSEDefaults                bool
	UseDependencies, StrongBlockers               bool
	UseDefaults, RequiredUse                      bool
	SlotOperators, StableMasks                    bool
	BDepend, ProfileDirectories, ActiveAnyOf      bool
	IDepend, ArbitraryUpdateNames                 bool
	StableDefaults, InheritProfileEAPI            bool
	NetworkTestException, PrivilegedTestException bool
}

// Lookup returns no capabilities for an unknown identifier. An omitted
// EAPI in a context with a default must be resolved by the caller.
func Lookup(name string) (f Features) {
	switch name {
	case "9":
		f.PrivilegedTestException = true
		f.StableDefaults, f.InheritProfileEAPI = true, true
		fallthrough
	case "8":
		f.NetworkTestException = true
		f.IDepend, f.ArbitraryUpdateNames = true, true
		fallthrough
	case "7":
		f.Executable, f.BDepend, f.ProfileDirectories, f.ActiveAnyOf = true, true, true, true
		fallthrough
	case "5", "6":
		f.SlotOperators, f.StableMasks = true, true
		fallthrough
	case "4":
		f.RequiredUse, f.UseDefaults = true, true
		fallthrough
	case "2", "3":
		f.UseDependencies, f.StrongBlockers = true, true
		fallthrough
	case "1":
		f.SlotDependencies, f.IUSEDefaults = true, true
		fallthrough
	case "0":
		f.Known = true
		f.PackageProvided = name != "7" && name != "8" && name != "9"
	}
	return f
}

// Known is the exact identifier predicate for metadata readers. Execution
// additionally requires Lookup(name).Executable.
func Known(name string) bool { return Lookup(name).Known }

// IgnoresDependency identifies later metadata fields that have no
// dependency semantics in this dialect. Unknown fields and EAPIs still
// need the caller's usual validation.
func (f Features) IgnoresDependency(class string) bool {
	return f.Known && (class == "BDEPEND" && !f.BDepend || class == "IDEPEND" && !f.IDepend)
}
