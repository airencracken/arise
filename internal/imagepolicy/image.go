// Package imagepolicy applies PMS image rules shared by source installs and
// binary package creation. It never changes the staging tree.
package imagepolicy

import (
	"fmt"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// Builder identifies the account used for unprivileged build phases.
// A nil builder preserves ownership, including on binary reinstalls.
type Builder struct{ UID, GID int }

func PortageBuilder() (*Builder, error) {
	account, err := user.Lookup("portage")
	if err != nil {
		return nil, fmt.Errorf("look up portage account: %w", err)
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil || uid < 0 {
		return nil, fmt.Errorf("invalid portage uid %q", account.Uid)
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil || gid < 0 {
		return nil, fmt.Errorf("invalid portage gid %q", account.Gid)
	}
	return &Builder{UID: uid, GID: gid}, nil
}

// Ownership maps the builder's user and primary group independently, so an
// explicitly assigned service user or group is retained (PMS 13.2–3).
func (b *Builder) Ownership(uid, gid int) (int, int) {
	if b != nil {
		if uid == b.UID {
			uid = 0
		}
		if gid == b.GID {
			gid = 0
		}
	}
	return uid, gid
}

// SymlinkTarget implements PMS 13.4.1. Remove only the literal image prefix. Cleaning the rest
// can change the destination when a symlink precedes "..".
func SymlinkTarget(image, target, eapi string) string {
	if strings.TrimSpace(eapi) == "9" || !filepath.IsAbs(target) {
		return target
	}
	image = strings.TrimRight(image, "/")
	if image != "" && target == image {
		return "/"
	}
	if strings.HasPrefix(target, image+"/") {
		return target[len(image):]
	}
	return target
}
