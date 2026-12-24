package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/portage"
)

func syncOption(options map[string]string, key string, fallback bool) (bool, error) {
	value, ok := options[key]
	if !ok {
		return fallback, nil
	}
	switch strings.ToLower(value) {
	case "yes", "true", "1", "on":
		return true, nil
	case "no", "false", "0", "off":
		return false, nil
	}
	return false, fmt.Errorf("%s must be yes or no, got %q", key, value)
}

// Resolve these options only for selected repositories. A first webrsync
// must work without an installed profile or a usable repository index.
func configureArchiveSync(targets []repositorySyncTarget, root string) error {
	for i := range targets {
		t := &targets[i]
		typ := strings.ToLower(strings.TrimSpace(t.SyncType))
		switch typ {
		case "zipfile", "zip", "tarball", "tar", "tarfile", "webrsync":
		default:
			continue
		}
		opts := t.SyncOptions
		for k := range opts {
			if strings.HasPrefix(k, "sync-archive-") && k != "sync-archive-verify-signature" && k != "sync-archive-signature-uri" {
				return fmt.Errorf("%s: unknown archive option %q", t.Name, k)
			}
		}
		t.Archive.KeyPath = opts["sync-openpgp-key-path"]
		if typ == "webrsync" {
			if err := configureWebRsync(t, root); err != nil {
				return fmt.Errorf("%s: %w", t.Name, err)
			}
			continue
		}
		if t.URL == "" {
			return fmt.Errorf("%s: archive sync requires sync-uri", t.Name)
		}
		t.Archive.SignatureURI = opts["sync-archive-signature-uri"]
		_, keySet := opts["sync-openpgp-key-path"]
		_, sigSet := opts["sync-archive-signature-uri"]
		verify, err := syncOption(opts, "sync-archive-verify-signature", keySet || sigSet)
		if err != nil {
			return fmt.Errorf("%s: %w", t.Name, err)
		}
		if !verify && (keySet || sigSet) {
			return fmt.Errorf("%s: signature settings conflict with sync-archive-verify-signature = no", t.Name)
		}
		if verify && !filepath.IsAbs(t.Archive.KeyPath) {
			return fmt.Errorf("%s: set sync-openpgp-key-path to an absolute public key path", t.Name)
		}
	}
	return nil
}

func configureWebRsync(t *repositorySyncTarget, root string) error {
	opts := t.SyncOptions
	verify, err := syncOption(opts, "sync-webrsync-verify-signature", true)
	if err != nil {
		return err
	}
	if !verify {
		return fmt.Errorf("Arise requires signed snapshots, set sync-webrsync-verify-signature = yes")
	}
	delta, err := syncOption(opts, "sync-webrsync-delta", false)
	if err != nil {
		return err
	}
	if delta {
		return fmt.Errorf("delta snapshots are unsupported, set sync-webrsync-delta = no for full snapshots")
	}
	t.Archive.KeepSnapshots, err = syncOption(opts, "sync-webrsync-keep-snapshots", false)
	if err != nil {
		return err
	}
	if _, set := opts["sync-openpgp-key-path"]; !set && t.Name == "gentoo" {
		t.Archive.KeyPath = prefixDefault("/usr/share/openpgp-keys/gentoo-release.asc")
	}
	if !filepath.IsAbs(t.Archive.KeyPath) {
		return fmt.Errorf("set sync-openpgp-key-path to an absolute public key path")
	}
	conf, err := portage.ParseMakeConf(filepath.Join(root, "make.conf"))
	if err != nil {
		return err
	}
	portage.ResolveMakeConfRefs(conf)
	// The shipped [gentoo] section has an rsync:// URI. Portage's
	// webrsync module instead takes its snapshot roots from GENTOO_MIRRORS.
	if t.URL == "" || strings.HasPrefix(t.URL, "rsync://") || strings.HasPrefix(t.URL, "mirror://gentoo/") {
		t.URL = strings.TrimSpace(commandEnv("GENTOO_MIRRORS", conf["GENTOO_MIRRORS"]))
		if t.URL == "" {
			t.URL = "https://distfiles.gentoo.org"
		}
	}
	t.Archive.DistDir = *distfilesDir
	if _, ok := os.LookupEnv("DISTDIR"); !ok && !explicitFlags(flag.CommandLine)["distfiles-dir"] && conf["DISTDIR"] != "" {
		t.Archive.DistDir = conf["DISTDIR"]
	}
	return nil
}
