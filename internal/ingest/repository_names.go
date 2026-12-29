package ingest

import (
	"bytes"
	"context"
	"slices"

	"github.com/dgraph-io/badger/v4"
)

// RepositoryNames lists distinct indexed category/package names without
// decoding every version in large repositories.
func RepositoryNames(ctx context.Context, db *badger.DB, repo string) ([]string, error) {
	logical := repoIndexPrefix + repo + "\x00"
	var names []string
	err := db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Prefix = scanPrefix(logical)
		opts.PrefetchValues = false
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Seek(opts.Prefix); it.ValidForPrefix(opts.Prefix); it.Next() {
			if err := ctx.Err(); err != nil {
				return err
			}
			item := it.Item()
			// Keys contain repo NUL cp NUL version NUL ... . Oversized
			// identities may end before the first or second separator.
			rest := item.Key()[len(opts.Prefix):]
			end := bytes.IndexByte(rest, 0)
			if end > 0 && len(logical)+end < retainedBytes {
				names = append(names, string(rest[:end]))
				continue
			}
			if err := item.Value(func(key []byte) error {
				primary, err := txn.Get(key)
				if err != nil {
					return err
				}
				return primary.Value(func(raw []byte) error {
					m, err := decodeValue(raw)
					if err == nil && m.Repository == repo {
						names = append(names, m.Key())
					}
					return err
				})
			}); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}
