package recoveryset

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
)

// Schema 2 signs the current directory evidence alongside the original
// archive. Every update is relative to that archive, never to an earlier
// set. This keeps a resume independently restorable after pruning.
const directorySchema = 2

type DirectoryRefresh struct {
	PayloadSHA256 string            `json:"payload_sha256"`
	Entries       []DirectoryUpdate `json:"entries"`
}

type DirectoryUpdate struct {
	Path          string `json:"path"`
	Size          int64  `json:"size"`
	MtimeUnixNano int64  `json:"mtime_unix_nano"`
}

func reuseChanges(old, fresh *binpkg.RecoveryManifest) (*DirectoryRefresh, string) {
	if old.Package != fresh.Package {
		return nil, "package identity changed"
	}
	if old.SourceVDBSHA256 != fresh.SourceVDBSHA256 {
		return nil, changedEvidence("VDB", old.SourceVDB, fresh.SourceVDB)
	}
	if len(old.Payload) != len(fresh.Payload) {
		return nil, "payload paths changed"
	}
	update := &DirectoryRefresh{PayloadSHA256: fresh.SourceRootSHA256}
	for i, now := range fresh.Payload {
		was := old.Payload[i]
		if was.Type == "directory" && now.Type == "directory" && was.Path == now.Path &&
			(was.Size != now.Size || was.MtimeUnixNano != now.MtimeUnixNano) {
			update.Entries = append(update.Entries, DirectoryUpdate{now.Path, now.Size, now.MtimeUnixNano})
		}
	}
	// No permission, ownership, xattr, VDB or file change can be expressed
	// by this delta. Require an exact match after applying it.
	if len(update.Entries) == 0 || update.apply(old) != nil || !reflect.DeepEqual(old, fresh) {
		return nil, changedEvidence("payload", old.Payload, fresh.Payload)
	}
	return update, "updated directory evidence"
}

func changedEvidence(area string, old, fresh []binpkg.FileEvidence) string {
	for i, item := range fresh {
		if i >= len(old) || !reflect.DeepEqual(item, old[i]) {
			return fmt.Sprintf("%s changed at %q", area, item.Path)
		}
	}
	if len(old) > len(fresh) {
		return fmt.Sprintf("%s removed %q", area, old[len(fresh)].Path)
	}
	return area + " evidence changed"
}

// Bind updates to canonical directory entries in the verified object.
// Require the entire resulting payload to match the new capture digest.
func (d *DirectoryRefresh) apply(m *binpkg.RecoveryManifest) error {
	if d == nil {
		return nil
	}
	next := 0
	for i := range m.Payload {
		if next == len(d.Entries) {
			break
		}
		entry := &m.Payload[i]
		change := d.Entries[next]
		if entry.Path != change.Path {
			continue
		}
		if entry.Type != "directory" || change.Size < 0 {
			return fmt.Errorf("recovery set: invalid directory update for %q", change.Path)
		}
		entry.Size, entry.MtimeUnixNano = change.Size, change.MtimeUnixNano
		next++
	}
	if next == 0 || next != len(d.Entries) {
		return fmt.Errorf("recovery set: missing or unordered directory updates")
	}
	m.SourceRootSHA256 = d.PayloadSHA256
	return m.ValidatePayloadDigest()
}

// Apply to the private extracted tree before the normal journaled merge.
// Directory size is filesystem-dependent and is evidence only.
func (d *DirectoryRefresh) restore(image string) error {
	if d == nil {
		return nil
	}
	tree, err := os.OpenRoot(image)
	if err != nil {
		return err
	}
	defer tree.Close()
	for _, entry := range d.Entries {
		info, err := tree.Lstat(filepath.FromSlash(entry.Path))
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("recovery set: expected directory %q", entry.Path)
		}
		stamp := time.Unix(0, entry.MtimeUnixNano)
		if err := tree.Chtimes(filepath.FromSlash(entry.Path), stamp, stamp); err != nil {
			return err
		}
	}
	return nil
}
