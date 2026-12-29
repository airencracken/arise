package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/gentooling"
)

type binaryAuditOptions struct {
	local   bool
	hosts   []string
	inspect bool
	mbps    float64
}

func (o *binaryAuditOptions) flags(f *flag.FlagSet) {
	f.BoolVar(&o.inspect, "inspect", false, "request signed metadata for selected hosted GPKGs (reveals package paths, requires signature flags)")
	f.Float64Var(&o.mbps, "download-mbps", 0, "estimate binary transfer at this many megabits per second")
	f.BoolVar(&o.local, "binaries", false, "compare cached binary packages")
	f.Func("binhost", "compare a hosted Packages index (HTTPS URL or configured, repeatable)", func(value string) error {
		o.hosts = append(o.hosts, value)
		return nil
	})
}

func (o binaryAuditOptions) validate() error {
	if math.IsNaN(o.mbps) || math.IsInf(o.mbps, 0) || o.mbps < 0 || (o.mbps > 0 && o.mbps < 0.001) {
		return fmt.Errorf("--download-mbps must be zero or a finite rate of at least 0.001 Mbps")
	}
	if (o.inspect || o.mbps > 0) && len(o.hosts) == 0 {
		return fmt.Errorf("--inspect and --download-mbps need --binhost URL or --binhost configured")
	}
	if o.inspect && (!*binpkgRequireSignature || !filepath.IsAbs(*binpkgTrustedKeyring) || strings.IndexFunc(*binpkgTrustedKeyring, unicode.IsControl) >= 0) {
		return fmt.Errorf("before audit, supply --binpkg-require-signature and --binpkg-trusted-keyring /absolute/path/to/trusted.gpg")
	}
	return nil
}

type auditBinary struct {
	selected       *binpkg.BinPkgInfo
	Cached         bool           `json:"cached,omitempty"`
	Verification   string         `json:"verification,omitempty"`
	InspectedBytes int64          `json:"inspected_bytes,omitempty"`
	Advice         string         `json:"advice,omitempty"`
	Timing         *binaryTiming  `json:"timing,omitempty"`
	Installed      string         `json:"installed,omitempty"`
	Source         string         `json:"source"`
	CPV            string         `json:"cpv,omitempty"`
	BuildID        string         `json:"build_id,omitempty"`
	Size           int64          `json:"size,omitempty"`
	USE            []string       `json:"use_changes,omitempty"`
	Settings       []auditSetting `json:"settings,omitempty"`
	Blockers       []string       `json:"blockers,omitempty"`
	Preview        string         `json:"preview,omitempty"`
}

type auditSetting struct {
	Status gentooling.BuildMatch `json:"status"`
	Name   string                `json:"name"`
	Local  string                `json:"local,omitempty"`
	Basis  string                `json:"local_basis"`
	Binary string                `json:"binary,omitempty"`
}

type auditSource struct {
	advertised map[string]bool
	inspect    func(*binpkg.BinPkgInfo) (*binpkg.BinPkgInfo, int64, error)
	name       string
	configured bool
	lookup     func(string) ([]*binpkg.BinPkgInfo, error)
}

func (o binaryAuditOptions) sources(ctx context.Context, cfg *portage.Config, wanted map[string]bool) ([]auditSource, error) {
	var sources []auditSource
	if o.local {
		policy := binpkg.SignaturePolicy(*binpkgRequireSignature, *binpkgTrustedKeyring)
		sources = append(sources, auditSource{name: "local", lookup: binpkg.NewLocalLookupWithPolicy(ctx, *binpkgDir, policy)})
	}
	configured := portage.ParseBinhostConfig(cfg)
	hosts, err := o.hostURLs(configured)
	if err != nil {
		return nil, err
	}
	for _, host := range hosts {
		idx, err := binpkg.FetchBinhostIndex(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", host, err)
		}
		sources = append(sources, hostedAuditSource(ctx, o.inspect, host, slices.ContainsFunc(configured, func(url string) bool { return strings.TrimRight(url, "/") == host }), idx, wanted))
	}
	return sources, nil
}

func (o binaryAuditOptions) hostURLs(configured []string) ([]string, error) {
	var hosts []string
	for _, host := range o.hosts {
		if host == "configured" {
			if len(configured) == 0 {
				return nil, fmt.Errorf("no PORTAGE_BINHOST in make.conf. Supply --binhost HTTPS-URL")
			}
			hosts = append(hosts, configured...)
		} else {
			hosts = append(hosts, host)
		}
	}
	var unique []string
	for _, host := range hosts {
		u, err := url.Parse(host)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("use --binhost with a plain HTTPS base URL without credentials, query, or fragment")
		}
		name := strings.TrimRight(host, "/")
		if !slices.Contains(unique, name) {
			unique = append(unique, name)
		}
	}
	return unique, nil
}

// Filter the index locally. Only explicit inspection makes a package-specific
// request, after the caller selects a candidate.
func hostedAuditSource(ctx context.Context, inspect bool, name string, configured bool, idx *binpkg.PackagesIndex, wanted map[string]bool) auditSource {
	items := map[string][]*binpkg.BinPkgInfo{}
	advertised := map[string]bool{}
	entries := map[*binpkg.BinPkgInfo]binpkg.PackageIndexEntry{}
	for _, entry := range idx.Packages {
		cat, pn, _, err := atom.SplitCPV(entry["CPV"])
		if err != nil || !wanted[cat+"/"+pn] {
			continue
		}
		if info, err := binpkg.PackageInfoFromIndex(entry, *binpkgDir); err == nil {
			items[info.CP()] = append(items[info.CP()], info)
			advertised[info.Path] = true
			entries[info] = entry
		}
	}
	src := auditSource{name: name, configured: configured, advertised: advertised, lookup: func(cp string) ([]*binpkg.BinPkgInfo, error) { return items[cp], nil }}
	policy := binpkg.SignaturePolicy(*binpkgRequireSignature, *binpkgTrustedKeyring)
	src.inspect = func(info *binpkg.BinPkgInfo) (*binpkg.BinPkgInfo, int64, error) {
		entry := entries[info]
		cached, err := binpkg.VerifiedCachedPackage(ctx, *binpkgDir, entry, policy)
		if err != nil || cached != nil || !inspect {
			return cached, 0, err
		}
		return binpkg.InspectHostedMetadata(ctx, name, entry, *binpkgTrustedKeyring)
	}
	return src
}

func (row worldAuditRow) binaryTargets() []string {
	targets := []string{row.CPV}
	for _, id := range row.Slow {
		if id != row.CPV {
			targets = append(targets, id)
		}
	}
	return targets
}

func (r *worldAuditReport) compareBinaries(ctx context.Context, o binaryAuditOptions, cfg *portage.Config, installed map[string]vdb.Package, times map[string]worldTime, compile map[string]float64) error {
	if len(r.Rows) == 0 || !o.local && len(o.hosts) == 0 {
		return nil
	}
	wanted := map[string]bool{}
	for _, row := range r.Rows {
		for _, id := range row.binaryTargets() {
			wanted[installed[id].CP()] = true
		}
	}
	sources, err := o.sources(ctx, cfg, wanted)
	if err != nil {
		return err
	}
	db, err := os.OpenRoot(*vdbDir)
	if err != nil {
		return err
	}
	defer db.Close()
	for i := range r.Rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		row := &r.Rows[i]
		for _, id := range row.binaryTargets() {
			if err := row.appendBinaries(db, cfg, installed[id], sources); err != nil {
				return err
			}
		}
		for j := range row.Binaries {
			c := &row.Binaries[j]
			c.recommend(times[c.Installed].prediction, compile[c.Installed], r.durations, o.mbps)
		}
	}
	return nil
}

func (row *worldAuditRow) appendBinaries(db *os.Root, cfg *portage.Config, p vdb.Package, sources []auditSource) error {
	settings, err := localSettings(db, cfg, p)
	if err != nil {
		return err
	}
	blocker, err := installedHookBlocker(db, p)
	if err != nil {
		return err
	}
	for _, source := range sources {
		items, err := source.lookup(p.CP())
		if err != nil {
			return err
		}
		result := source.compare(p, settings, items)
		if err := source.inspectSelection(p, settings, &result); err != nil {
			return err
		}
		result.selected = nil
		if result.CPV != "" && blocker != "" {
			result.Blockers = append(result.Blockers, blocker)
			result.Preview = ""
		}
		row.Binaries = append(row.Binaries, result)
	}
	return nil
}

func (source auditSource) inspectSelection(p vdb.Package, settings []auditSetting, result *auditBinary) error {
	if result.selected == nil || source.inspect == nil {
		return nil
	}
	info, n, err := source.inspect(result.selected)
	if err != nil {
		return fmt.Errorf("inspect %s from %s: %w", result.CPV, source.name, err)
	}
	switch {
	case n > 0:
		*result = source.compare(p, settings, []*binpkg.BinPkgInfo{info})
		result.Verification, result.InspectedBytes = "signed_metadata", n
	case info != nil:
		*result = (auditSource{name: "local"}).compare(p, settings, []*binpkg.BinPkgInfo{info})
		result.Source, result.Cached = source.name, true
	}
	return nil
}

func installedHookBlocker(db *os.Root, p vdb.Package) (string, error) {
	if binpkg.BinaryExecutionABIError(p.PhaseEnvABI) == nil {
		return "", nil
	}
	phases, err := installedSetting(db, p.CPV(), "DEFINED_PHASES")
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if binpkg.BinaryLifecycleError(phases) == nil {
		return "", nil
	}
	return fmt.Sprintf("installed %s has hooks saved with Arise phase ABI %s. Review a source rebuild before switching to binaries", p.CPV(), p.PhaseEnvABI), nil
}

func configuredSettings(cfg *portage.Config, p vdb.Package) ([]auditSetting, error) {
	env, err := cfg.PackageExecutionEnvironmentFor(p.CPV(), p.Slot, p.Repository, nil)
	if err != nil {
		return nil, err
	}
	var result []auditSetting
	for _, name := range []string{"CHOST", "ABI", "CFLAGS", "CXXFLAGS", "LDFLAGS", "RUSTFLAGS"} {
		result = append(result, auditSetting{Name: name, Local: env[name], Basis: "configured"})
	}
	return result, nil
}

func localSettings(db *os.Root, cfg *portage.Config, p vdb.Package) ([]auditSetting, error) {
	result, err := configuredSettings(cfg, p)
	if err != nil {
		return nil, err
	}
	for i := range result {
		s := &result[i]
		value, err := installedSetting(db, p.CPV(), s.Name)
		if err == nil {
			s.Local, s.Basis = value, "installed"
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		if s.Local == "" {
			s.Basis = "unknown"
		}
	}
	return result, nil
}

func installedSetting(db *os.Root, id, name string) (string, error) {
	// Root.OpenFile can resolve a symlink within the root even with O_NOFOLLOW.
	// Require the actual metadata entry and the opened file to agree.
	path := filepath.Join(id, name)
	entry, err := db.Lstat(path)
	if err != nil {
		return "", err
	}
	if !entry.Mode().IsRegular() {
		return "", fmt.Errorf("invalid installed %s for %s", name, id)
	}
	f, err := db.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(entry, info) || !info.Mode().IsRegular() || info.Size() > 65536 {
		return "", fmt.Errorf("invalid installed %s for %s", name, id)
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if len(data) > 65536 {
		return "", fmt.Errorf("oversized %s for %s", name, id)
	}
	return strings.TrimSpace(string(data)), err
}

func (src auditSource) verification() string {
	if src.name != "local" {
		return "index"
	}
	if *binpkgRequireSignature {
		return "signed_archive"
	}
	return "local_unverified"
}

func (src auditSource) compare(p vdb.Package, settings []auditSetting, items []*binpkg.BinPkgInfo) auditBinary {
	installed, _ := atom.ParseVersion(p.Version)
	var best *binpkg.BinPkgInfo
	var version *atom.Version
	result := auditBinary{Source: src.name}
	for _, info := range items {
		v, err := atom.ParseVersion(info.Version)
		if err != nil || info.CP() != p.CP() || info.Slot != p.Slot || v.Compare(installed) < 0 {
			continue
		}
		c := compareBuild(p, info, settings)
		if best != nil && !preferBuild(c, result, v.Compare(version), info.BuildTime, best.BuildTime) {
			continue
		}
		best, version, result = info, v, c
		result.Source = src.name
	}
	result.Installed = p.CPV()
	result.selected = best
	if best != nil {
		result.Verification = src.verification()
	}
	if best == nil || len(result.Blockers) > 0 || len(result.USE) > 0 {
		return result
	}
	mode := "--getbinpkgonly"
	switch {
	case src.name == "local":
		mode = "--usepkgonly"
	case !src.configured:
		return result
	}
	options := ""
	if src.name == "local" && *binpkgDir != flag.Lookup("binpkg-dir").DefValue {
		if strings.IndexFunc(*binpkgDir, unicode.IsControl) >= 0 {
			result.Blockers = append(result.Blockers, "choose a binary cache path without control characters")
			return result
		}
		options += " --binpkg-dir " + auditPath(*binpkgDir)
	}
	if *binpkgRequireSignature {
		options += " --binpkg-require-signature --binpkg-trusted-keyring " + auditPath(*binpkgTrustedKeyring)
	}
	result.Preview = "arise --pretend " + mode + " --binpkg-respect-use" + options + " =" + result.CPV
	return result
}

func auditPath(path string) string {
	return "'" + strings.ReplaceAll(path, "'", "'\\''") + "'"
}

func preferBuild(a, b auditBinary, version int, at, bt int64) bool {
	if (len(a.Blockers) == 0) != (len(b.Blockers) == 0) {
		return len(a.Blockers) == 0
	}
	if len(a.USE) != len(b.USE) {
		return len(a.USE) < len(b.USE)
	}
	if version != 0 {
		return version > 0
	}
	return at > bt
}

func compareBuild(p vdb.Package, info *binpkg.BinPkgInfo, settings []auditSetting) auditBinary {
	c := auditBinary{CPV: info.CPV(), BuildID: info.BuildID, Size: info.Size, Settings: slices.Clone(settings)}
	values := map[string]string{"CHOST": info.CHOST, "ABI": info.ABI, "CFLAGS": info.CFLAGS, "CXXFLAGS": info.CXXFLAGS, "LDFLAGS": info.LDFLAGS, "RUSTFLAGS": info.RUSTFLAGS}
	if *binpkgRequireSignature && (!filepath.IsAbs(*binpkgTrustedKeyring) || strings.IndexFunc(*binpkgTrustedKeyring, unicode.IsControl) >= 0) {
		c.Blockers = append(c.Blockers, "provide --binpkg-trusted-keyring with an absolute path without control characters")
	}
	policy := binpkg.CompatibilityPolicy{EPrefix: targetPrefix(), Slot: p.Slot, Repository: p.Repository, RequireSupportedLifecycle: true, SignedHooks: *binpkgRequireSignature}
	local := gentooling.BuildProfile{USE: p.Use, Settings: map[string]string{}}
	for _, s := range settings {
		local.Settings[s.Name] = s.Local
	}
	diff := gentooling.CompareBuilds(local, gentooling.BuildProfile{USE: strings.Fields(info.Use), Settings: values})
	c.USE = diff.USEChanges
	for i, s := range settings {
		for _, d := range diff.Settings {
			if d.Name == s.Name {
				c.Settings[i].Binary, c.Settings[i].Status = d.Candidate, d.Status
			}
		}
		switch s.Name {
		case "CHOST":
			policy.CHOST = s.Local
		case "ABI":
			policy.ABI = s.Local
		}
	}
	if p.Subslot != "" && p.Subslot != info.EffectiveSubslot() {
		c.Blockers = append(c.Blockers, "subslot changes, check dependent rebuilds")
	}
	match, err := binpkg.FindCompatibleCandidate([]*binpkg.BinPkgInfo{info}, "="+info.CPV(), policy)
	if err != nil {
		c.Blockers = append(c.Blockers, err.Error())
	} else if match == nil {
		c.Blockers = append(c.Blockers, "binary origin, prefix, architecture, EAPI, or execution ABI mismatch")
	}
	return c
}

// Combine identical changes for display only. Keep the original evidence
// for each variable in JSON, including its installed or configured basis.
func (c auditBinary) displaySettings() []auditSetting {
	var out []auditSetting
	positions := map[auditSetting]int{}
	for _, s := range c.Settings {
		key := s
		key.Name = ""
		if i, ok := positions[key]; ok {
			out[i].Name += ", " + s.Name
			continue
		}
		positions[key] = len(out)
		out = append(out, s)
	}
	return out
}

func (c auditBinary) write(b *strings.Builder) {
	fmt.Fprintf(b, "\n%s  |  %s\n", c.Installed, c.Source)
	if c.CPV == "" {
		fmt.Fprintln(b, "  No readable same-slot binary at this version or newer.")
		return
	}
	fmt.Fprintf(b, "  %s (%s)", c.CPV, formatSize(c.Size))
	if c.BuildID != "" {
		fmt.Fprintf(b, "  build %q", c.BuildID)
	}
	fmt.Fprintln(b)
	if len(c.USE) > 0 {
		fmt.Fprintf(b, "  USE changes %q\n", strings.Join(c.USE, " "))
	} else {
		fmt.Fprintln(b, "  Enabled USE flags match.")
	}
	var unknown []string
	for _, s := range c.displaySettings() {
		if s.Status == gentooling.BuildUnknown {
			unknown = append(unknown, s.Name)
			continue
		}
		if s.Status == gentooling.BuildChanged {
			fmt.Fprintf(b, "  %s (%s) %q -> %q\n", s.Name, s.Basis, s.Local, s.Binary)
		}
	}
	if len(unknown) > 0 {
		fmt.Fprintf(b, "  Cannot compare %s (missing metadata).\n", strings.Join(unknown, ", "))
	}
	c.writeEvidence(b)
	for _, why := range c.Blockers {
		fmt.Fprintf(b, "  Blocked by %q\n", why)
	}
	if c.Preview != "" {
		fmt.Fprintln(b, "  Preview with", c.Preview)
	} else if c.needsDownload() && len(c.Blockers) == 0 && len(c.USE) == 0 {
		fmt.Fprintln(b, "  Configure the host in PORTAGE_BINHOST before previewing.")
	}
}

func runBinaryAudit(ctx context.Context, args []string, out, stderr io.Writer) int {
	var filters worldAuditOptions
	o := &filters.binaries
	f := flag.NewFlagSet("audit binary", flag.ContinueOnError)
	f.SetOutput(stderr)
	o.flags(f)
	f.Var(&filters.logs, "log", "merge log, repeat oldest first")
	f.Var(&filters.transactions, "transaction-log", "Arise transaction log, repeat oldest first")
	since := f.String("since", "180d", "count completed merges since a date or duration ago")
	machine := f.Bool("json", *jsonOutput, "emit JSON")
	f.Usage = func() {
		fmt.Fprintln(stderr, "Usage: arise audit binary [--binaries] [--binhost URL|configured] [--inspect] NAME ...")
		f.PrintDefaults()
	}
	if err := f.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if f.NArg() == 0 {
		f.Usage()
		return 2
	}
	if len(o.hosts) == 0 {
		o.local = true
	}
	filters.now, filters.sort = time.Now(), "review"
	if err := filters.validate(*since); err != nil {
		fmt.Fprintln(stderr, "audit binary:", err)
		return 2
	}
	if err := writeBinaryAudit(ctx, out, filters, f.Args(), *machine); err != nil {
		fmt.Fprintln(stderr, "audit binary:", err)
		return 1
	}
	return 0
}

func writeBinaryAudit(ctx context.Context, out io.Writer, filters worldAuditOptions, patterns []string, machine bool) error {
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return err
	}
	pkgs, err := vdb.ScanResolverState(*vdbDir)
	if err != nil {
		return err
	}
	r := worldAuditReport{}
	selected := map[string]bool{}
	for _, p := range pkgs {
		if historyMatches(mergehistory.Event{Package: p.CP(), CPV: p.CPV()}, patterns) {
			selected[p.CP()] = true
			r.Rows = append(r.Rows, worldAuditRow{CPV: p.CPV()})
		}
	}
	if len(r.Rows) == 0 {
		return fmt.Errorf("no matching installed packages")
	}
	// Even when filtering by exact CPV, readTimes needs to know about
	// other installed slots before it can use older versions as samples.
	installed := map[string]vdb.Package{}
	for _, p := range pkgs {
		if selected[p.CP()] {
			installed[p.CPV()] = p
		}
	}
	times, err := r.readTimes(ctx, filters, installed)
	if err != nil {
		return err
	}
	compile, err := r.readCompile(ctx, filters, installed)
	if err != nil {
		return err
	}
	if err := r.compareBinaries(ctx, filters.binaries, cfg, installed, times, compile); err != nil {
		return err
	}
	type result struct {
		CPV      string        `json:"cpv"`
		Binaries []auditBinary `json:"binaries"`
	}
	var rows []result
	var b strings.Builder
	for _, row := range r.Rows {
		rows = append(rows, result{row.CPV, row.Binaries})
		if !machine {
			for _, c := range row.Binaries {
				c.write(&b)
			}
		}
	}
	if machine {
		return json.NewEncoder(out).Encode(map[string]any{"schema": "arise.audit-binary.v1", "rows": rows, "warnings": r.Warnings})
	}
	for _, w := range r.Warnings {
		fmt.Fprintln(&b, w)
	}
	fmt.Fprintln(&b, "\nMetadata comparison only. Preview dependency resolution and verify trust before installing.")
	_, err = io.WriteString(out, b.String())
	return err
}
