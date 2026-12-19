package merge

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/atom"
	"golang.org/x/sys/unix"
)

const emptyObjectMD5 = "d41d8cd98f00b204e9800998ecf8427e"

// Older Arise wrote _SLOT_SUBSLOT. Portage and current Arise write -SLOT.
// Reuse an existing marker only when the predecessor still owns the
// unchanged legacy sibling. The ordinary cross-package check still runs.
func (cfg *MergeConfig) adoptKeepMarker(vdbPath string, entries []contentsEntry, rel, source, target string, live os.FileInfo) bool {
	if cfg.RestoreVDB || filepath.Dir(vdbPath) != filepath.Join(cfg.VdbDir, cfg.Category) {
		return false
	}
	before, err := atom.Parse(cfg.Category + "/" + filepath.Base(vdbPath))
	if err != nil || before.Version == nil || before.Package != cfg.Package {
		return false
	}
	incoming := strings.TrimSpace(cfg.VDBMetadata["SLOT"])
	main, _, _ := strings.Cut(incoming, "/")
	base := ".keep_" + cfg.Category + "_" + cfg.Package
	if atom.ValidateSlot(incoming) != nil || filepath.Base(rel) != base+"-"+main {
		return false
	}
	data, err := readInstalledFile(filepath.Join(vdbPath, "SLOT"))
	if err != nil {
		return false
	}
	slot := strings.TrimSpace(string(data))
	previous, _, _ := strings.Cut(slot, "/")
	if atom.ValidateSlot(slot) != nil || previous != main || !cfg.sameKeepMarker(source, target, live) {
		return false
	}
	legacy := filepath.Join("/", filepath.Dir(rel), base+"_"+strings.ReplaceAll(slot, "/", "_"))
	path := filepath.Join(cfg.RootDir, legacy)
	info, err := os.Lstat(path)
	if err != nil || !plainKeepMarker(path, info) {
		return false
	}
	for _, entry := range entries {
		if entry.Type == "obj" && entry.Path == legacy && entry.MD5 == emptyObjectMD5 && entry.Mtime == info.ModTime().Unix() {
			if cfg.keepMarkers == nil {
				cfg.keepMarkers = make(map[string]os.FileInfo)
			}
			cfg.keepMarkers[rel] = live
			return true
		}
	}
	return false
}

func (cfg *MergeConfig) sameKeepMarker(source, target string, live os.FileInfo) bool {
	staged, err := os.Lstat(source)
	if err != nil || !plainKeepMarker(source, staged) || !plainKeepMarker(target, live) {
		return false
	}
	a, b := staged.Sys().(*syscall.Stat_t), live.Sys().(*syscall.Stat_t)
	uid, gid := cfg.Builder.Ownership(int(a.Uid), int(a.Gid))
	return uid == int(b.Uid) && gid == int(b.Gid)
}

func plainKeepMarker(path string, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || info.Mode() != 0644 || info.Size() != 0 || stat.Nlink != 1 {
		return false
	}
	n, err := unix.Llistxattr(path, nil)
	return err == nil && n == 0
}
