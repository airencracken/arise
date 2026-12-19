package news

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/gentooling"
)

func TestNewsPlanAllowlist(t *testing.T) {
	for _, line := range []string{"# emerge -avuDN @world", "$ arise --update --deep --newuse @world"} {
		s, ok := parseOperation(line)
		if !ok || s.Kind != "install" || !slices.Equal(s.Flags, []string{"--update", "--deep", "--newuse"}) || !slices.Equal(s.Targets, []string{"@world"}) {
			t.Fatal(line, s)
		}
	}
	s, ok := parseOperation("emerge -1v '>=cat/tool-2:0' \"dev/lang\"")
	if !ok || !slices.Equal(s.Targets, []string{">=cat/tool-2:0", "dev/lang"}) {
		t.Fatal(s)
	}
	for _, line := range []string{"emerge --depclean extra", "emerge --nodeps cat/tool", "emerge --unmerge cat/tool", "emerge cat/tool $(touch /oops)", "emerge cat/tool && echo hi", "emerge cat/tool | tee file", "emerge cat/tool >file", "emerge >=cat/tool-1", "emerge cat/tool;touch /oops", "emerge 'cat/tool", "emerge \"cat/tool$HOME\"", "emerge cat/tool `cmd`", "emerge cat/tool*", "emerge !cat/tool", "emerge @unknown", "emerge -u", "USE=x emerge cat/tool", "emerge cat/tool 2>&1"} {
		if _, ok := parseOperation(line); ok {
			t.Errorf("accepted %q", line)
		}
	}
	lines := compileLines("emerge cat/foo \\\nemerge cat/bar\n\n# emerge --depclean\nmanual", 10)
	if len(lines) != 3 || lines[0].Kind != "review" || lines[0].Last != 11 || lines[1].Kind != "depclean" || lines[1].First != 13 || lines[2].First != 14 {
		t.Fatal(lines)
	}
}

func TestNewsPlanScope(t *testing.T) {
	dir := t.TempDir()
	paths := gentooling.NewsPaths{RepositoryName: "gentoo", NewsDirectory: dir, StateDirectory: dir}
	old, latest, other := "2025-11-01-old", "2026-01-01-new", "2026-02-01-ignore"
	write := func(id, extra string) {
		if err := os.MkdirAll(filepath.Join(dir, id), 0755); err != nil {
			t.Fatal(err)
		}
		text := "Title: Update\nRevision: 3\nNews-Item-Format: 2.0\n" + extra + "\n\nemerge cat/tool\n"
		if err := os.WriteFile(filepath.Join(dir, id, id+".en.txt"), []byte(strings.ReplaceAll(text, "\n", "\r\n")), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(old, "Display-If-Installed: cat/tool")
	write(latest, "Supersedes: "+old+"\nDisplay-If-Profile: desktop/*\nDisplay-If-Installed: cat/tool\nDisplay-If-Keyword: amd64")
	write(other, "Display-If-Installed: >=cat/tool-4")
	unread := filepath.Join(dir, "news-gentoo.unread")
	if err := os.WriteFile(unread, []byte(old+"\n"+other+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	state, err := gentooling.ReadNewsState(t.Context(), paths, gentooling.NewsContext{Architecture: "amd64", Profile: "desktop/one", InstalledPackages: []gentooling.PackageID{{Category: "cat", Name: "tool", Version: "2"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Select(state, "", ""); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if got, err := Select(state, "2025-09-01", ""); err != nil || len(got) != 1 || got[0].ID != latest || got[0].Revision != 3 || got[0].Steps[0].First != 9 {
		t.Fatal(got, err)
	}
	if _, err := Select(state, "", old); err == nil {
		t.Fatal("selected obsolete item")
	}
	if _, err := Select(state, "", other); err == nil {
		t.Fatal("selected inapplicable item")
	}
	if got, err := Select(state, "", latest); err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
}
