package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/gob"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/dgraph-io/badger/v4"
)

const (
	keyPrefix          = "pkg:"
	fingerprintPrefix  = "fp:"
	cpIndexPrefix      = "idx:cp:"
	slotIndexPrefix    = "idx:slot:"
	repoIndexPrefix    = "idx:repo:"
	keywordIndexPrefix = "idx:keyword:"
	licenseIndexPrefix = "idx:license:"
	eapiIndexPrefix    = "idx:eapi:"
	schemaKey          = "meta:schema"
	writerKey          = "meta:writer"
	SchemaVersion      = 3
	maxBatchSize       = 250
)

// WriterVersion is set by the CLI before opening a writable database.
var WriterVersion = "unknown"

type ReconcileStats struct {
	Seen      int
	Changed   int
	Unchanged int
	Removed   int
}

// OpenDB opens or creates a BadgerDB database at the given path.
// Callers are responsible for closing the returned DB via db.Close().
func OpenDB(path string) (*badger.DB, error) {
	opts := badger.DefaultOptions(path).
		WithValueLogFileSize(1 << 30).
		WithValueThreshold(1 << 20).
		WithLoggingLevel(badger.WARNING)

	db, err := badger.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("ingest: open db: %w", err)
	}
	if err := ensureSchema(db, true); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// OpenReadOnlyDB opens an existing index without creating files or taking a
// writer lock. Read-only commands must use this path so an index maintained by
// root remains usable by ordinary users.
func OpenReadOnlyDB(path string) (*badger.DB, error) {
	pin, err := pinView(path)
	if err != nil {
		return nil, fmt.Errorf("ingest: prepare private read-only value-log view: %w", err)
	}
	defer pin.Close()
	opts := badger.DefaultOptions(path).
		WithReadOnly(true).
		WithValueDir(pin.Name()).
		WithLogger(nil)
	db, err := badger.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("ingest: open read-only db: %w", err)
	}
	if err := ensureSchema(db, false); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// Badger v4 opens value logs and DISCARD O_RDWR even in read-only mode. Keep
// the authoritative system index immutable and give each user a small private
// value-log view; SSTables remain shared directly from the published snapshot.
func prepareReadOnlyValueDir(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	identity := sha256.Sum256([]byte(resolved + "\x00" + strconv.FormatInt(info.ModTime().UnixNano(), 10)))
	cacheBase, err := os.UserCacheDir()
	if err != nil || cacheBase == "" {
		cacheBase = os.TempDir()
	}
	root := filepath.Join(cacheBase, "arise", "badger-readonly")
	if err := os.MkdirAll(root, 0700); err != nil {
		root = tempViewRoot()
		if fallbackErr := os.MkdirAll(root, 0700); fallbackErr != nil {
			return "", fmt.Errorf("cache directory: %v; temporary fallback: %w", err, fallbackErr)
		}
	}
	target := filepath.Join(root, fmt.Sprintf("%x", identity[:12]))
	if _, err := os.Stat(filepath.Join(target, ".complete")); err == nil {
		return target, nil
	}
	temporary, err := os.MkdirTemp(root, ".build-")
	if err != nil {
		root = tempViewRoot()
		if fallbackErr := os.MkdirAll(root, 0700); fallbackErr != nil {
			return "", fmt.Errorf("user cache: %v; temporary fallback: %w", err, fallbackErr)
		}
		target = filepath.Join(root, fmt.Sprintf("%x", identity[:12]))
		if _, statErr := os.Stat(filepath.Join(target, ".complete")); statErr == nil {
			return target, nil
		}
		temporary, err = os.MkdirTemp(root, ".build-")
		if err != nil {
			return "", err
		}
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(temporary)
		}
	}()
	entries, err := os.ReadDir(resolved)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || (name != "DISCARD" && filepath.Ext(name) != ".vlog") {
			continue
		}
		if err := copyFile(filepath.Join(resolved, name), filepath.Join(temporary, name)); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(temporary, ".complete"), nil, 0600); err != nil {
		return "", err
	}
	if err := os.Rename(temporary, target); err != nil {
		if _, statErr := os.Stat(filepath.Join(target, ".complete")); statErr != nil {
			return "", err
		}
	} else {
		cleanup = false
		// A failed eviction must not make the published index unavailable.
		_, _ = inspectViews(context.Background(), root, time.Now(), 15, true, filepath.Base(target))
	}
	return target, nil
}

func copyFile(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func ensureSchema(db *badger.DB, writable bool) error {
	var version int
	err := db.View(func(txn *badger.Txn) error {
		item, err := txn.Get([]byte(schemaKey))
		if err == badger.ErrKeyNotFound {
			return nil
		}
		if err != nil {
			return err
		}
		return item.Value(func(value []byte) error {
			parsed, err := strconv.Atoi(string(value))
			if err != nil {
				return fmt.Errorf("invalid schema version %q", value)
			}
			version = parsed
			return nil
		})
	})
	if err != nil {
		return fmt.Errorf("ingest: read schema: %w", err)
	}
	if version > SchemaVersion {
		return fmt.Errorf("ingest: database schema %d is newer than supported schema %d; upgrade Arise", version, SchemaVersion)
	}
	if writable && version < SchemaVersion {
		if err := ResetPackageIndex(db); err != nil {
			return fmt.Errorf("ingest: migrate schema %d to %d: %w", version, SchemaVersion, err)
		}
		if err := db.Update(func(txn *badger.Txn) error { return txn.Set([]byte(schemaKey), []byte(strconv.Itoa(SchemaVersion))) }); err != nil {
			return fmt.Errorf("ingest: initialize schema: %w", err)
		}
	}
	if writable {
		if err := db.Update(func(txn *badger.Txn) error {
			return txn.Set([]byte(writerKey), []byte(WriterVersion))
		}); err != nil {
			return fmt.Errorf("ingest: record writer version: %w", err)
		}
	}
	return nil
}

// MakeReadable publishes repository-derived index data for unprivileged query
// commands. The index contains no privileged package-manager state.
func MakeReadable(path string) error {
	return filepath.Walk(path, func(current string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if info.IsDir() {
			mode = 0755
		}
		if err := os.Chmod(current, mode); err != nil {
			return fmt.Errorf("publish %s: %w", current, err)
		}
		return nil
	})
}

// ResetPackageIndex removes all indexed package metadata while preserving any
// future non-package keys stored in the same database.
func ResetPackageIndex(db *badger.DB) error {
	if err := db.DropPrefix([]byte(keyPrefix)); err != nil {
		return fmt.Errorf("ingest: reset package index: %w", err)
	}
	if err := db.DropPrefix([]byte(fingerprintPrefix)); err != nil {
		return fmt.Errorf("ingest: reset fingerprint index: %w", err)
	}
	for _, prefix := range []string{cpIndexPrefix, slotIndexPrefix, repoIndexPrefix, keywordIndexPrefix, licenseIndexPrefix, eapiIndexPrefix} {
		if err := db.DropPrefix([]byte(prefix)); err != nil {
			return fmt.Errorf("ingest: reset secondary index %s: %w", prefix, err)
		}
	}
	return nil
}

// Ingest reads PackageMetadata entries from the channel and writes them into
// the BadgerDB using batched writes. It returns the total number of entries
// ingested.
func Ingest(db *badger.DB, entries <-chan *metadata.PackageMetadata) (int, error) {
	return IngestWithProgress(db, entries, nil)
}

// IngestWithProgress is like Ingest and reports the committed entry count
// after each batch. The callback runs synchronously and should return quickly.
func IngestWithProgress(db *badger.DB, entries <-chan *metadata.PackageMetadata, progress func(int)) (int, error) {
	count := 0
	batchCount := 0
	wb := db.NewWriteBatch()
	defer wb.Cancel()

	for entry := range entries {
		if entry == nil {
			continue
		}

		var buf bytes.Buffer
		enc := gob.NewEncoder(&buf)
		if err := enc.Encode(entry); err != nil {
			return count, fmt.Errorf("ingest: encode %s: %w", entry.Key(), err)
		}

		key := encodeRecordKey(entry)
		val := buf.Bytes()

		if err := wb.Set(key, val); err != nil {
			return count, fmt.Errorf("ingest: write batch set %s (%d bytes): %w", entry.Key(), len(val), err)
		}
		if err := setSecondaryIndexes(wb, entry); err != nil {
			return count, err
		}

		batchCount++
		count++

		if batchCount >= maxBatchSize {
			if err := wb.Flush(); err != nil {
				return count, fmt.Errorf("ingest: flush: %w", err)
			}
			wb.Cancel()
			wb = db.NewWriteBatch()
			batchCount = 0
			if progress != nil {
				progress(count)
			}
		}
	}

	if batchCount > 0 {
		if err := wb.Flush(); err != nil {
			return count, fmt.Errorf("ingest: final flush: %w", err)
		}
		if progress != nil {
			progress(count)
		}
	}

	return count, nil
}

// ReconcileWithProgress incrementally updates changed package records and
// returns the set of keys observed in the source snapshot. Call RemoveMissing
// only when the source walk completed without errors.
func ReconcileWithProgress(db *badger.DB, entries <-chan *metadata.PackageMetadata, progress func(int)) (ReconcileStats, map[string]struct{}, error) {
	stats := ReconcileStats{}
	seen := make(map[string]struct{})
	selected := make(map[string]*metadata.PackageMetadata)
	for entry := range entries {
		if entry == nil {
			continue
		}
		stats.Seen++
		key := entry.RepositoryCPVKey()
		seen[key] = struct{}{}
		if current := selected[key]; current == nil || preferMetadataFingerprint(entry, current) {
			selected[key] = entry
		}
		if progress != nil {
			progress(stats.Seen)
		}
	}
	if err := checkUniqueVersions(selected); err != nil {
		return stats, seen, err
	}
	existingFingerprints, err := loadFingerprints(db)
	if err != nil {
		return stats, seen, fmt.Errorf("load fingerprint index: %w", err)
	}
	wb := db.NewWriteBatch()
	defer wb.Cancel()
	batchCount := 0

	flush := func() error {
		if batchCount == 0 {
			return nil
		}
		if err := wb.Flush(); err != nil {
			return err
		}
		wb.Cancel()
		wb = db.NewWriteBatch()
		batchCount = 0
		return nil
	}

	for key, entry := range selected {
		fingerprint, err := metadata.Fingerprint(entry)
		if err != nil {
			return stats, seen, fmt.Errorf("fingerprint %s: %w", key, err)
		}
		existingFingerprint := existingFingerprints[storageIdentity(key)]
		if existingFingerprint == fingerprint {
			stats.Unchanged++
		} else {
			previous, err := queryIdentity(db, key)
			if err != nil {
				return stats, seen, fmt.Errorf("read previous %s: %w", key, err)
			}
			var buf bytes.Buffer
			if err := gob.NewEncoder(&buf).Encode(entry); err != nil {
				return stats, seen, fmt.Errorf("encode %s: %w", key, err)
			}
			if err := wb.Set(encodeIdentityKey(key), buf.Bytes()); err != nil {
				return stats, seen, fmt.Errorf("write batch set %s: %w", key, err)
			}
			if err := wb.Set(encodeFingerprintKey(key), fingerprint[:]); err != nil {
				return stats, seen, fmt.Errorf("write fingerprint %s: %w", key, err)
			}
			if err := deleteSecondaryIndexes(wb, previous); err != nil {
				return stats, seen, err
			}
			if err := setSecondaryIndexes(wb, entry); err != nil {
				return stats, seen, err
			}
			batchCount++
			stats.Changed++
			if batchCount >= maxBatchSize {
				if err := flush(); err != nil {
					return stats, seen, fmt.Errorf("flush incremental batch: %w", err)
				}
			}
		}
	}
	if err := flush(); err != nil {
		return stats, seen, fmt.Errorf("final incremental flush: %w", err)
	}
	return stats, seen, nil
}

// PreferMetadata reports which of two records for a package Query would select.
func PreferMetadata(candidate, current *metadata.PackageMetadata) bool {
	candidateVersion, _ := atom.ParseVersion(candidate.Version)
	currentVersion, _ := atom.ParseVersion(current.Version)
	if candidateVersion == nil {
		if currentVersion == nil {
			if candidate.Version != current.Version {
				return candidate.Version > current.Version
			}
			return preferMetadataFingerprint(candidate, current)
		}
		return false
	}
	if currentVersion == nil {
		return true
	}
	if comparison := candidateVersion.Compare(currentVersion); comparison != 0 {
		return comparison > 0
	}
	if candidate.OverlayIndex != current.OverlayIndex {
		return candidate.OverlayIndex > current.OverlayIndex
	}
	return preferMetadataFingerprint(candidate, current)
}

func preferMetadataFingerprint(candidate, current *metadata.PackageMetadata) bool {
	candidateFingerprint, candidateErr := metadata.Fingerprint(candidate)
	currentFingerprint, currentErr := metadata.Fingerprint(current)
	if candidateErr != nil || currentErr != nil {
		return false
	}
	return bytes.Compare(candidateFingerprint[:], currentFingerprint[:]) > 0
}

// RemoveMissing deletes indexed packages absent from a successfully completed
// source walk.
func RemoveMissing(db *badger.DB, seen map[string]struct{}) (int, error) {
	type staleRecord struct {
		key      []byte
		identity string
		metadata *metadata.PackageMetadata
	}
	var stale []staleRecord
	err := db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Prefix = []byte(keyPrefix)
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Seek(opts.Prefix); it.ValidForPrefix(opts.Prefix); it.Next() {
			key := it.Item().KeyCopy(nil)
			identity := strings.TrimPrefix(string(key), keyPrefix)
			if _, ok := seen[identity]; !ok {
				var m *metadata.PackageMetadata
				if err := it.Item().Value(func(value []byte) error {
					var decodeErr error
					m, decodeErr = decodeValue(value)
					return decodeErr
				}); err != nil {
					return err
				}
				// The walk returns full logical identities even for compact keys.
				if _, active := seen[m.RepositoryCPVKey()]; active {
					continue
				}
				stale = append(stale, staleRecord{key: key, identity: identity, metadata: m})
			}
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("scan stale packages: %w", err)
	}
	wb := db.NewWriteBatch()
	defer wb.Cancel()
	for _, record := range stale {
		if err := wb.Delete(record.key); err != nil {
			return 0, fmt.Errorf("delete stale package: %w", err)
		}
		if err := wb.Delete(encodeFingerprintKey(record.identity)); err != nil {
			return 0, fmt.Errorf("delete stale fingerprint: %w", err)
		}
		if err := deleteSecondaryIndexes(wb, record.metadata); err != nil {
			return 0, err
		}
	}
	if len(stale) > 0 {
		if err := wb.Flush(); err != nil {
			return 0, fmt.Errorf("flush stale packages: %w", err)
		}
	}
	return len(stale), nil
}

// Query retrieves the preferred PackageMetadata for a category/package key.
// All versions remain stored; this compatibility API selects by repository
// priority and then Gentoo version ordering.
func Query(db *badger.DB, cp string) (*metadata.PackageMetadata, error) {
	return QueryMatching(db, cp, nil)
}

// QueryMatching selects the preferred record among recognized versions.
// A predicate must never see metadata from a future dialect (PMS 2.1).
func QueryMatching(db *badger.DB, cp string, match func(*metadata.PackageMetadata) bool) (*metadata.PackageMetadata, error) {
	var selected *metadata.PackageMetadata
	err := visitVersions(db, cp, func(candidate *metadata.PackageMetadata) {
		if candidate.KnownEAPI() && (match == nil || match(candidate)) && (selected == nil || PreferMetadata(candidate, selected)) {
			selected = candidate
		}
	})
	if err != nil {
		return nil, fmt.Errorf("ingest: query: %w", err)
	}
	return selected, nil
}

// QueryVersions retains each recognized repository CPV separately.
func QueryVersions(db *badger.DB, cp string) ([]*metadata.PackageMetadata, error) {
	var records []*metadata.PackageMetadata
	err := visitVersions(db, cp, func(m *metadata.PackageMetadata) {
		if m.KnownEAPI() {
			records = append(records, m)
		}
	})
	if err != nil {
		return nil, fmt.Errorf("ingest: query versions: %w", err)
	}
	return records, nil
}

// UnknownIdentity is reserved for diagnosing an exact CPV with no
// recognized candidate. Expose the identifier, never the package's fields.
func UnknownIdentity(db *badger.DB, cp, version, repo string) (*metadata.PackageMetadata, error) {
	var identity *metadata.PackageMetadata
	err := visitVersions(db, cp, func(m *metadata.PackageMetadata) {
		if m.KnownEAPI() || m.Version != version || (repo != "" && repo != m.Repository) {
			return
		}
		if identity == nil || m.RepositoryPriority > identity.RepositoryPriority {
			identity = &metadata.PackageMetadata{Category: m.Category, Package: m.Package, Version: m.Version, Repository: m.Repository, RepositoryPriority: m.RepositoryPriority, EAPI: m.EAPI}
		}
	})
	return identity, err
}

// Decide whether to use the old schema by key presence, before filtering.
// Unknown current records must not resurrect a stale schema 1 value.
func visitVersions(db *badger.DB, cp string, visit func(*metadata.PackageMetadata)) error {
	consider := func(val []byte) error {
		m, err := decodeValue(val)
		// A shortened seek prefix can also match neighboring names.
		if err == nil && (len(keyPrefix)+len(cp)+1 <= retainedBytes || m.Key() == cp) {
			visit(m)
		}
		return err
	}
	return db.View(func(txn *badger.Txn) error {
		prefix := scanPrefix(keyPrefix + cp + "\x00")
		opts := badger.DefaultIteratorOptions
		opts.Prefix = prefix
		// A CP usually has just a handful of contiguous versions. Avoid
		// launching asynchronous prefetch jobs for each individual lookup.
		opts.PrefetchValues = false
		it := txn.NewIterator(opts)
		defer it.Close()
		it.Seek(prefix)
		if !it.ValidForPrefix(prefix) {
			// Schema 1 stored a single record directly at pkg:<CP>.
			item, err := txn.Get(encodeKey(cp))
			if err == badger.ErrKeyNotFound {
				return nil
			}
			if err != nil {
				return err
			}
			return item.Value(consider)
		}
		for ; it.ValidForPrefix(prefix); it.Next() {
			if err := it.Item().Value(consider); err != nil {
				return err
			}
		}
		return nil
	})
}

// QuerySlot returns repository CPV records indexed under an exact SLOT.
func QuerySlot(db *badger.DB, slot string) ([]*metadata.PackageMetadata, error) {
	return querySecondary(db, slotIndexPrefix, slot)
}

// QueryRepository returns every CPV record belonging to a repository name.
func QueryRepository(db *badger.DB, repository string) ([]*metadata.PackageMetadata, error) {
	return querySecondary(db, repoIndexPrefix, repository)
}

func QueryKeyword(db *badger.DB, keyword string) ([]*metadata.PackageMetadata, error) {
	return querySecondary(db, keywordIndexPrefix, keyword)
}

func QueryLicense(db *badger.DB, license string) ([]*metadata.PackageMetadata, error) {
	return querySecondary(db, licenseIndexPrefix, license)
}

func QueryEAPI(db *badger.DB, eapi string) ([]*metadata.PackageMetadata, error) {
	return querySecondary(db, eapiIndexPrefix, eapi)
}

// QueryRange iterates over all entries whose key matches the given prefix.
// The callback fn is called for each decoded entry. Iteration stops early if
// fn returns io.EOF.
func QueryRange(db *badger.DB, prefix string, fn func(*metadata.PackageMetadata) error) error {
	var decoder scanDecoder
	return db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Prefix = scanPrefix(prefix)

		it := txn.NewIterator(opts)
		defer it.Close()

		for it.Seek(opts.Prefix); it.ValidForPrefix(opts.Prefix); it.Next() {
			item := it.Item()
			err := item.Value(func(val []byte) error {
				m, decodeErr := decoder.decode(val)
				if decodeErr != nil || !m.KnownEAPI() || !matchesPrefix(m, prefix) {
					return decodeErr
				}
				return fn(m)
			})
			if err != nil {
				if err == io.EOF {
					return nil
				}
				return err
			}
		}
		return nil
	})
}

// QueryAll iterates over recognized primary package records while excluding schema,
// fingerprint, and secondary-index keys.
func QueryAll(db *badger.DB, fn func(*metadata.PackageMetadata) error) error {
	return QueryRange(db, keyPrefix, fn)
}

// QueryRangeParallel retains database iterator order while decoding values in
// parallel. Repository metadata decoding is CPU-heavy and independent per CPV;
// callbacks remain serial and deterministic.
func QueryRangeParallel(db *badger.DB, prefix string, workers int, fn func(*metadata.PackageMetadata) error) error {
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers < 2 {
		return QueryRange(db, prefix, fn)
	}
	// Publication must reject a corrupt snapshot before exposing any row.
	var decoded []*metadata.PackageMetadata
	err := ScanRangeParallel(db, prefix, workers, func(m *metadata.PackageMetadata) error {
		decoded = append(decoded, m)
		return nil
	})
	if err != nil {
		return err
	}
	for _, value := range decoded {
		if err := fn(value); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
	return nil
}

// ScanRangeParallel decodes bounded batches and visits records in iterator
// order. Earlier batches may have been visited when a later record fails.
// Search discards partial results on error. Atomic callers use QueryRangeParallel.
func ScanRangeParallel(db *badger.DB, prefix string, workers int, fn func(*metadata.PackageMetadata) error) error {
	if workers < 2 {
		return QueryRange(db, prefix, fn)
	}
	const batchSize = 512
	type record struct {
		raw []byte
		m   *metadata.PackageMetadata
		err error
	}
	batch := make([]record, batchSize)
	decoders := make([]scanDecoder, min(workers, batchSize))
	return db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Prefix = scanPrefix(prefix)
		opts.PrefetchValues = false
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Seek(opts.Prefix); it.ValidForPrefix(opts.Prefix); {
			n := 0
			for n < len(batch) && it.ValidForPrefix(opts.Prefix) {
				raw, err := it.Item().ValueCopy(batch[n].raw[:0])
				if err != nil {
					return err
				}
				batch[n].raw = raw
				n++
				it.Next()
			}
			var wait sync.WaitGroup
			for start := range min(workers, n) {
				wait.Go(func() {
					for i := start; i < n; i += workers {
						batch[i].m, batch[i].err = decoders[start].decode(batch[i].raw)
					}
				})
			}
			wait.Wait()
			for _, record := range batch[:n] {
				if record.err != nil {
					return record.err
				}
				if !record.m.KnownEAPI() || !matchesPrefix(record.m, prefix) {
					continue
				}
				if err := fn(record.m); err != nil {
					if err == io.EOF {
						return nil
					}
					return err
				}
			}
		}
		return nil
	})
}

// QueryKeys reads names from keys unless the requested prefix or the
// name itself extends beyond the stored prefix of an oversized key.
// The callback receives canonical category/package strings.
func QueryKeys(db *badger.DB, prefix string, fn func(string) error) error {
	return db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Prefix = scanPrefix(prefix)
		opts.PrefetchValues = false

		it := txn.NewIterator(opts)
		defer it.Close()
		last := ""
		var longNames map[string]bool
		for it.Seek(opts.Prefix); it.ValidForPrefix(opts.Prefix); it.Next() {
			cp, err := indexedName(it.Item(), prefix)
			if err != nil {
				return err
			}
			if cp == "" || cp == last {
				continue
			}
			// Version digests can interleave names sharing the same prefix.
			if len(keyPrefix)+len(cp) >= retainedBytes {
				if longNames == nil {
					longNames = make(map[string]bool)
				}
				if longNames[cp] {
					continue
				}
				longNames[cp] = true
			}
			last = cp
			if err := fn(cp); err != nil {
				if err == io.EOF {
					return nil
				}
				return err
			}
		}
		return nil
	})
}

// CountRecords validates and counts primary package keys without decoding
// values. Badger verifies table integrity while opening the candidate; every
// value was already encoded during reconciliation.
func CountRecords(db *badger.DB) (int, error) {
	count := 0
	err := db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Prefix = []byte(keyPrefix)
		opts.PrefetchValues = false
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Seek(opts.Prefix); it.ValidForPrefix(opts.Prefix); it.Next() {
			count++
		}
		return nil
	})
	return count, err
}

// PMS 3.1 and 3.2 do not bound name or version lengths. Badger limits
// keys to 65,000 bytes. Keep existing keys unchanged and retain a searchable
// prefix for oversized ones. Five NULs cannot occur in a logical key (even a
// secondary index has only four separators). Values keep the original text.
const (
	maxIndexKeyBytes = 65000
	retainedBytes    = 4096
)

func compactKey(key string, limit int) string {
	if len(key) <= limit {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	return key[:retainedBytes] + "\x00\x00\x00\x00\x00" + string(sum[:])
}

func storageIdentity(identity string) string {
	// Primary and fingerprint indexes must agree on the physical identity.
	return compactKey(identity, maxIndexKeyBytes-len(keyPrefix))
}

func scanPrefix(prefix string) []byte {
	return []byte(prefix[:min(len(prefix), retainedBytes)])
}

func matchesPrefix(m *metadata.PackageMetadata, prefix string) bool {
	return len(prefix) <= retainedBytes || strings.HasPrefix(keyPrefix+m.RepositoryCPVKey(), prefix)
}

func indexedName(item *badger.Item, prefix string) (string, error) {
	key := item.Key()
	cp, _, _ := bytes.Cut(bytes.TrimPrefix(key, []byte(keyPrefix)), []byte{0})
	if len(prefix) <= retainedBytes && len(keyPrefix)+len(cp) < retainedBytes {
		return string(cp), nil
	}
	var name string
	err := item.Value(func(raw []byte) error {
		m, err := decodeValue(raw)
		if err == nil && matchesPrefix(m, prefix) {
			name = m.Key()
		}
		return err
	})
	return name, err
}

func encodeKey(cp string) []byte {
	return []byte(keyPrefix + cp)
}

func encodeRecordKey(m *metadata.PackageMetadata) []byte {
	return encodeIdentityKey(m.RepositoryCPVKey())
}

func encodeIdentityKey(identity string) []byte {
	return []byte(keyPrefix + storageIdentity(identity))
}

func encodeFingerprintKey(identity string) []byte {
	return []byte(fingerprintPrefix + storageIdentity(identity))
}

func secondaryKey(prefix, value, identity string) []byte {
	return []byte(compactKey(prefix+value+"\x00"+identity, maxIndexKeyBytes))
}

func secondaryKeys(m *metadata.PackageMetadata) [][]byte {
	identity := m.RepositoryCPVKey()
	keys := [][]byte{secondaryKey(cpIndexPrefix, m.Key(), identity)}
	add := func(prefix, value string) {
		if value != "" {
			keys = append(keys, secondaryKey(prefix, value, identity))
		}
	}
	add(slotIndexPrefix, m.SLOT)
	add(repoIndexPrefix, m.Repository)
	for _, keyword := range strings.Fields(m.KEYWORDS) {
		add(keywordIndexPrefix, keyword)
	}
	for _, license := range strings.Fields(m.LICENSE) {
		add(licenseIndexPrefix, license)
	}
	add(eapiIndexPrefix, m.EAPI)
	return keys
}

func setSecondaryIndexes(wb *badger.WriteBatch, m *metadata.PackageMetadata) error {
	if !m.KnownEAPI() {
		return nil
	}
	primary := encodeRecordKey(m)
	for _, key := range secondaryKeys(m) {
		if err := wb.Set(key, primary); err != nil {
			return fmt.Errorf("write secondary index %q: %w", key, err)
		}
	}
	return nil
}

func deleteSecondaryIndexes(wb *badger.WriteBatch, m *metadata.PackageMetadata) error {
	if m == nil {
		return nil
	}
	for _, key := range secondaryKeys(m) {
		if err := wb.Delete(key); err != nil {
			return fmt.Errorf("delete secondary index %q: %w", key, err)
		}
	}
	return nil
}

func querySecondary(db *badger.DB, indexPrefix, value string) ([]*metadata.PackageMetadata, error) {
	var records []*metadata.PackageMetadata
	err := db.View(func(txn *badger.Txn) error {
		logical := indexPrefix + value + "\x00"
		prefix := scanPrefix(logical)
		opts := badger.DefaultIteratorOptions
		opts.Prefix = prefix
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
			if err := it.Item().Value(func(primary []byte) error {
				item, err := txn.Get(primary)
				if err != nil {
					return err
				}
				return item.Value(func(encoded []byte) error {
					m, err := decodeValue(encoded)
					if err == nil && m.KnownEAPI() {
						if len(logical) > retainedBytes && !bytes.Equal(it.Item().Key(), secondaryKey(indexPrefix, value, m.RepositoryCPVKey())) {
							return nil
						}
						records = append(records, m)
					}
					return err
				})
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("ingest: query secondary index: %w", err)
	}
	return records, nil
}

func queryIdentity(db *badger.DB, identity string) (*metadata.PackageMetadata, error) {
	var m *metadata.PackageMetadata
	err := db.View(func(txn *badger.Txn) error {
		item, err := txn.Get(encodeIdentityKey(identity))
		if err == badger.ErrKeyNotFound {
			return nil
		}
		if err != nil {
			return err
		}
		return item.Value(func(value []byte) error {
			var decodeErr error
			m, decodeErr = decodeValue(value)
			return decodeErr
		})
	})
	return m, err
}

func loadFingerprints(db *badger.DB) (map[string][32]byte, error) {
	fingerprints := make(map[string][32]byte)
	err := db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Prefix = []byte(fingerprintPrefix)
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Seek(opts.Prefix); it.ValidForPrefix(opts.Prefix); it.Next() {
			cp := strings.TrimPrefix(string(it.Item().Key()), fingerprintPrefix)
			if err := it.Item().Value(func(value []byte) error {
				if len(value) != 32 {
					return fmt.Errorf("invalid fingerprint length %d for %s", len(value), cp)
				}
				var fingerprint [32]byte
				copy(fingerprint[:], value)
				fingerprints[cp] = fingerprint
				return nil
			}); err != nil {
				return err
			}
		}
		return nil
	})
	return fingerprints, err
}

func decodeValue(val []byte) (*metadata.PackageMetadata, error) {
	buf := bytes.NewBuffer(val)
	dec := gob.NewDecoder(buf)
	var m metadata.PackageMetadata
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return &m, nil
}

func DecodeEntry(val []byte) (*metadata.PackageMetadata, error) {
	return decodeValue(val)
}

// A raw CPV key distinguishes 1 and 1-r0, but PMS 3.4 forbids both
// spellings in one repository. Check the complete snapshot before any
// write batch can be flushed. Identical records have already coalesced.
func checkUniqueVersions(selected map[string]*metadata.PackageMetadata) error {
	type packageKey struct{ repo, path, cat, pn string }
	packages := make(map[packageKey][]*atom.Version)
	for _, entry := range selected {
		key := packageKey{entry.Repository, entry.RepositoryPath, entry.Category, entry.Package}
		v, err := atom.ParseVersion(entry.Version)
		if err != nil {
			return fmt.Errorf("%s: %w", entry.CPV(), err)
		}
		packages[key] = append(packages[key], v)
	}
	for key, versions := range packages {
		if len(versions) < 2 {
			continue
		}
		slices.SortFunc(versions, (*atom.Version).Compare)
		for i, v := range versions[1:] {
			if versions[i].Compare(v) == 0 {
				cp := key.cat + "/" + key.pn
				return fmt.Errorf("repository %q has equivalent versions %s-%s and %s-%s", key.repo, cp, versions[i], cp, v)
			}
		}
	}
	return nil
}
