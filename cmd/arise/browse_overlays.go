package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
)

const overlayCatalogURL = "https://api.gentoo.org/overlays/repositories.xml"
const maxOverlayCatalog = 4 << 20

type overlayListing struct {
	Name         string `xml:"name"`
	Quality      string `xml:"quality,attr"`
	Status       string `xml:"status,attr"`
	Homepage     string `xml:"homepage"`
	Descriptions []struct {
		Lang string `xml:"lang,attr"`
		Text string `xml:",chardata"`
	} `xml:"description"`
}

type overlayCatalog struct {
	label   string
	entries []overlayListing
}

func readOverlayCatalog(r io.Reader, label string) (*overlayCatalog, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxOverlayCatalog+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxOverlayCatalog {
		return nil, fmt.Errorf("overlay catalog exceeds 4 MiB")
	}
	var doc struct {
		XMLName xml.Name         `xml:"repositories"`
		Repos   []overlayListing `xml:"repo"`
	}
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("invalid overlay catalog: %w", err)
	}
	c := &overlayCatalog{label: label}
	for _, entry := range doc.Repos {
		entry.Name = strings.TrimSpace(entry.Name)
		if atom.ValidRepositoryName(entry.Name) && entry.Name != "DEFAULT" {
			c.entries = append(c.entries, entry)
		}
	}
	if len(c.entries) == 0 {
		return nil, fmt.Errorf("no valid repositories in overlay catalog")
	}
	return c, nil
}

// Read eselect-repository's cache without running a module or changing its files.
func cachedOverlayCatalog() *overlayCatalog {
	missing := &overlayCatalog{label: "No catalog. f fetches it."}
	dir, err := os.UserCacheDir()
	if err != nil {
		return missing
	}
	file, err := os.OpenFile(filepath.Join(dir, "eselect-repo", "repositories.xml"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return missing
	}
	invalid := &overlayCatalog{label: "Unreadable catalog. f retries online."}
	if err != nil {
		return invalid
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return invalid
	}
	c, err := readOverlayCatalog(file, "Cached "+info.ModTime().Format(time.DateOnly))
	if err != nil {
		return invalid
	}
	return c
}

func fetchOverlayCatalog(ctx context.Context) (*overlayCatalog, error) {
	client := http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, overlayCatalogURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("catalog fetch failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("catalog fetch failed (HTTP %d)", resp.StatusCode)
	}
	return readOverlayCatalog(resp.Body, "Fetched "+time.Now().Format(time.DateOnly))
}

type deskOverlay struct {
	configured *portage.RepoEntry
	listing    *overlayListing
	installed  []string
}

func (o *deskOverlay) group() int {
	if o.configured != nil {
		return 0
	}
	if len(o.installed) > 0 {
		return 1
	}
	return 2
}

func (o *deskOverlay) details() string {
	var b strings.Builder
	if r := o.configured; r != nil {
		fmt.Fprintf(&b, "# Configured repository\n%s\n", r.Location)
		// A configured sync URI can contain credentials. Only show its host.
		host := ""
		if u, err := url.Parse(r.SyncURI); err == nil {
			host = u.Hostname()
		}
		if r.SyncType != "" || host != "" {
			fmt.Fprintf(&b, "Sync   %s   %s\n", r.SyncType, host)
		}
	} else if len(o.installed) > 0 {
		b.WriteString("! Installed packages name this repository, but it is no longer configured.\n")
	}
	if o.group() != 2 {
		fmt.Fprintf(&b, "%s\nEnter to browse packages from this repository.\n", reportCount(len(o.installed), "installed package"))
	}
	if l := o.listing; l != nil {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("# Gentoo overlay catalog\n")
		fmt.Fprintln(&b, l.description())
		fmt.Fprintln(&b, strings.TrimSpace(l.Status+"   "+l.Quality))
		if home := l.homepage(); home != "" {
			fmt.Fprintln(&b, home)
		}
		if o.group() == 2 {
			b.WriteString("\nListed only. Review the source and maintainers before enabling.\n")
		}
	}
	if len(o.installed) > 0 {
		b.WriteString("\n# Installed here\n")
		b.WriteString(strings.Join(o.installed, "\n"))
	}
	return b.String()
}

func browseOverlays(ctx context.Context, catalog *overlayCatalog) (browseList, error) {
	p := browseList{title: "OVERLAYS", column: "Status"}
	repos, err := portage.ReadEffectiveReposConf(*portageConfigRoot)
	if err != nil {
		return p, err
	}
	pkgs, issues, err := vdb.ScanWithIssues(ctx, *vdbDir, false)
	if err != nil {
		return p, err
	}
	if catalog == nil {
		catalog = cachedOverlayCatalog()
	}
	all := make(map[string]*deskOverlay)
	entry := func(name string) *deskOverlay {
		if all[name] == nil {
			all[name] = &deskOverlay{}
		}
		return all[name]
	}
	for i, r := range repos {
		if r.Name != "DEFAULT" && r.Name != "" {
			entry(r.Name).configured = &repos[i]
		}
	}
	for i, l := range catalog.entries {
		entry(l.Name).listing = &catalog.entries[i]
	}
	for _, pkg := range pkgs {
		if pkg.Repository != "" {
			o := entry(pkg.Repository)
			o.installed = append(o.installed, pkg.CP())
		}
	}
	names := slices.Sorted(maps.Keys(all))
	slices.SortStableFunc(names, func(a, b string) int { return all[a].group() - all[b].group() })
	var counts [3]int
	for _, name := range names {
		o := all[name]
		slices.Sort(o.installed)
		o.installed = slices.Compact(o.installed)
		group := o.group()
		counts[group]++
		tag := []string{"configured", "former", "listed"}[group]
		p.add(name, tag, o.details(), o.fields())

	}
	p.summary = fmt.Sprintf("%s   %d configured   %d listed only", catalog.label, counts[0], counts[2])
	if counts[1] > 0 {
		p.summary += fmt.Sprintf("   %d former sources", counts[1])
	}
	if len(issues) > 0 {
		p.incomplete = true
		p.summary = "Incomplete installed database. Check arise doctor vdb.   " + catalog.label
	}
	return p, ctx.Err()
}
func (l overlayListing) description() string {
	var desc string
	for _, d := range l.Descriptions {
		if desc == "" || d.Lang == "en" {
			desc = d.Text
		}
		if d.Lang == "en" {
			break
		}
	}
	return strings.Join(strings.Fields(desc), " ")
}
func (l overlayListing) homepage() string {
	if u, err := url.Parse(strings.TrimSpace(l.Homepage)); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
		return u.Scheme + "://" + u.Host + u.EscapedPath()
	}
	return ""
}

func (o *deskOverlay) fields() map[string]any {
	data := map[string]any{"installed": o.installed, "configured": o.configured != nil}
	if r := o.configured; r != nil {
		data["location"] = r.Location
		data["sync_type"] = r.SyncType
		if u, err := url.Parse(r.SyncURI); err == nil {
			data["host"] = u.Hostname()
		}
	}
	if l := o.listing; l != nil {
		data["quality"] = l.Quality
		data["status"] = l.Status
		data["description"] = l.description()
		data["homepage"] = l.homepage()
	}
	return data
}
