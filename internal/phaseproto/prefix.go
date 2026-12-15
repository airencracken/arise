package phaseproto

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// NormalizePrefix accepts the two spellings of a native installation. Reject
// traversal before cleaning so that an invalid target cannot collapse to /.
func NormalizePrefix(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") || strings.Contains(path+"/", "/../") {
		return "", fmt.Errorf("EPREFIX must be an absolute path without parent components, got %q", path)
	}
	return strings.TrimSuffix(filepath.Clean(path), "/"), nil
}

// EffectiveSysroot implements the DEPEND offset selection in PMS table 8.3.
// EAPI 7 defined ESYSROOT as SYSROOT plus EPREFIX for all three cases.
// Arguments and result use ebuild spelling (the native root is empty).
func EffectiveSysroot(eapi, root, sysroot, broot, prefix string) string {
	switch {
	case eapi == "7" || sysroot == root:
		return sysroot + prefix
	case sysroot == "":
		return broot
	default:
		return sysroot
	}
}

// PathVariables is shared by the live worker and the VDB environment writer.
// ED is absent without an image. In particular it must never point directly
// at the installed prefix during removal.
func (r Request) PathVariables() map[string]string {
	path := func(raw string) string { return EbuildPathVariable(r.EAPI, raw) }
	root, sysroot, broot := path(r.RootDir), path(r.SysrootDir), path(r.BrootDir)
	prefix := path(r.EPrefix)
	image, ed := path(r.ImageDir), ""
	if r.ImageDir != "" {
		ed = image + prefix
	}
	return map[string]string{
		"ROOT": root, "EROOT": root + prefix, "EPREFIX": prefix,
		"SYSROOT": sysroot, "BROOT": broot,
		"ESYSROOT": EffectiveSysroot(r.EAPI, root, sysroot, broot, prefix),
		"D":        image, "ED": ed,
	}
}

func (r Request) preparePrefixImage() error {
	if r.ImageDir == "" || (r.Phase != "src_install" && !slices.Contains(r.Phases, "src_install")) {
		return nil
	}
	prefix, err := NormalizePrefix(r.EPrefix)
	if err != nil || prefix == "" {
		return err
	}
	root, err := os.OpenRoot(r.ImageDir)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.MkdirAll(strings.TrimPrefix(prefix, "/"), 0755)
}
