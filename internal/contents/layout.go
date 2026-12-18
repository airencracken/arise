package contents

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var layoutLinks = [...]struct{ name, target string }{
	{"/bin", "usr/bin"},
	{"/sbin", "usr/sbin"},
	{"/lib", "usr/lib"},
	{"/lib32", "usr/lib32"},
	{"/lib64", "usr/lib64"},
	{"/libx32", "usr/libx32"},
	{"/usr/sbin", "bin"},
	{"/lib/systemd", "../usr/lib/systemd"},
}

// LayoutDirectories lists compatibility links that a VDB record may still
// describe as directories. Check parent aliases before nested ones.
func LayoutDirectories() []string {
	names := make([]string, len(layoutLinks))
	for i, link := range layoutLinks {
		names[i] = link.name
	}
	return names
}

// LayoutLink resolves only known, relative links to real directories.
// Inspect every component so even a valid-looking link cannot redirect
// a capture through another link in a mounted root.
func LayoutLink(root *os.Root, alias string) (string, error) {
	name := strings.TrimPrefix(alias, "/")
	target, err := root.Readlink(name)
	if err != nil {
		return "", err
	}
	recognized := alias == "/sbin" && target == "usr/bin"
	for _, link := range layoutLinks {
		if alias == link.name && target == link.target {
			recognized = true
			break
		}
	}
	if !recognized {
		return "", fmt.Errorf("unexpected layout link %s -> %s", alias, target)
	}
	physical := filepath.Join(filepath.Dir(name), target)
	for _, start := range []string{filepath.Dir(name), physical} {
		for dir := start; dir != "."; dir = filepath.Dir(dir) {
			st, err := root.Lstat(dir)
			if err != nil {
				return "", err
			}
			if !st.IsDir() {
				return "", fmt.Errorf("expected directory at /%s", dir)
			}
		}
	}
	return "/" + physical, nil
}
