package fetch

import (
	"bufio"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/portage"

	"golang.org/x/crypto/blake2b"
)

func downloadURL(u *url.URL) bool {
	return u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "ftp")
}

func automaticGentooSources(name string, cfg FetchConfig) []string {
	seen := make(map[string]bool)
	var bases []string
	for _, base := range cfg.GentooMirrors {
		base = strings.TrimRight(strings.TrimSpace(base), "/")
		if base == "" {
			continue
		}
		if !strings.HasSuffix(base, "/distfiles") {
			base += "/distfiles"
		}
		parsed, err := url.Parse(base)
		if err != nil || !downloadURL(parsed) || seen[base] {
			continue
		}
		seen[base] = true
		bases = append(bases, base)
	}
	// Gentoo's current distfile layout is `filename-hash BLAKE2B 8`,
	// meaning the first byte of the BLAKE2b-512 filename digest is a
	// directory component. Keep the historical flat path as a fallback for
	// independently operated mirrors that have not adopted this layout.
	digest := blake2b.Sum512([]byte(name))
	name = url.PathEscape(name)
	result := make([]string, 0, len(bases)*2)
	for _, base := range bases {
		result = append(result, fmt.Sprintf("%s/%02x/%s", base, digest[0], name))
	}
	for _, base := range bases {
		result = append(result, base+"/"+name)
	}
	return result
}

// RepositoryMirrors merges profiles/thirdpartymirrors by group, keeping
// the nearest declaration and inheriting missing groups from masters.
func RepositoryMirrors(root, name string, entries []portage.RepoEntry) (map[string][]string, error) {
	if name == "" || len(entries) == 0 {
		if err := portage.ValidateRepositoryProfiles(root); err != nil {
			return nil, err
		}
		return LoadMirrorGroups(filepath.Join(root, "profiles", "thirdpartymirrors"))
	}
	dirs, err := portage.RepositoryLookupDirectories(entries, name)
	if err != nil {
		return nil, err
	}
	if filepath.Clean(dirs[0]) != filepath.Clean(root) {
		selected, err := os.Stat(root)
		if err != nil {
			return nil, err
		}
		configured, err := os.Stat(dirs[0])
		if err != nil {
			return nil, err
		}
		if !os.SameFile(selected, configured) {
			return nil, fmt.Errorf("fetch: repository %s changed location, refresh metadata and replan", name)
		}
	}
	groups := map[string][]string{}
	for _, dir := range dirs {
		list, err := LoadMirrorGroups(filepath.Join(dir, "profiles", "thirdpartymirrors"))
		if err != nil {
			return nil, err
		}
		for key, urls := range list {
			if _, ok := groups[key]; !ok {
				groups[key] = urls
			}
		}
	}
	return groups, nil
}

func LoadMirrorGroups(path string) (map[string][]string, error) {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return map[string][]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fetch: open thirdpartymirrors: %w", err)
	}
	groups, parseErr := ParseMirrorGroups(file)
	closeErr := file.Close()
	if parseErr != nil {
		return nil, parseErr
	}
	if closeErr != nil {
		return nil, fmt.Errorf("fetch: close thirdpartymirrors: %w", closeErr)
	}
	return groups, nil
}

// ParseMirrorGroups reads Portage profiles/thirdpartymirrors format while
// preserving group and URI order.
func ParseMirrorGroups(reader io.Reader) (map[string][]string, error) {
	groups := make(map[string][]string)
	in := bufio.NewReader(reader)
	for line := 1; ; line++ {
		raw, err := in.ReadString('\n')
		if err != nil && err != io.EOF {
			return nil, fmt.Errorf("fetch: read thirdpartymirrors: %w", err)
		}
		text, _, _ := strings.Cut(raw, "#")
		fields := strings.Fields(text)
		if len(fields) == 1 {
			return nil, fmt.Errorf("fetch: thirdpartymirrors line %d has no URI", line)
		}
		if len(fields) > 1 {
			groups[fields[0]] = append(groups[fields[0]], fields[1:]...)
		}
		if err == io.EOF {
			break
		}
	}
	return groups, nil
}

func expandMirrorSource(source string, cfg FetchConfig) ([]string, error) {
	parsed, err := url.Parse(source)
	if err != nil {
		return nil, fmt.Errorf("fetch: invalid source URI %q: %w", source, err)
	}
	if parsed.Scheme != "mirror" {
		return []string{source}, nil
	}
	group := parsed.Host
	if group == "" {
		return nil, fmt.Errorf("fetch: mirror URI %q has no group", source)
	}
	bases := cfg.MirrorGroups[group]
	if group == "gentoo" && len(cfg.GentooMirrors) != 0 {
		// Keep administrator preferences first without dropping the
		// repository endpoints of an explicitly named mirror group.
		bases = append(slices.Clone(cfg.GentooMirrors), bases...)
	}
	if len(bases) == 0 {
		return nil, fmt.Errorf("fetch: mirror group %q has no configured endpoints", group)
	}
	relative := strings.TrimPrefix(parsed.EscapedPath(), "/")
	if relative == "" {
		return nil, fmt.Errorf("fetch: mirror URI %q has no path", source)
	}
	result := make([]string, 0, len(bases))
	for _, base := range bases {
		base = strings.TrimSpace(base)
		if base == "" {
			continue
		}
		candidate := strings.TrimRight(base, "/") + "/" + relative
		if parsed.RawQuery != "" || parsed.ForceQuery {
			candidate += "?" + parsed.RawQuery
		}
		endpoint, err := url.Parse(candidate)
		if err != nil || !downloadURL(endpoint) {
			// One unavailable transport must not discard usable peers.
			continue
		}
		result = append(result, candidate)
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("fetch: mirror group %q has no usable endpoints", group)
	}
	return result, nil
}
