package binpkg

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/crypto/blake2b"
)

// Both acquisition paths hash the complete advertised file, including tar
// padding. Limit reading to one byte past SIZE to detect oversized responses.
type indexedReader struct {
	io.Reader
	remaining *io.LimitedReader
	hashes    map[string]hash.Hash
}

func newIndexedReader(ctx context.Context, src io.Reader, size int64, entry PackageIndexEntry) indexedReader {
	limit := &io.LimitedReader{R: gpkgReader{ctx, src}, N: size + 1}
	r := indexedReader{remaining: limit, hashes: map[string]hash.Hash{}}
	if entry["SHA512"] != "" {
		r.hashes["SHA512"] = sha512.New()
	}
	if entry["BLAKE2B"] != "" {
		r.hashes["BLAKE2B"], _ = blake2b.New512(nil)
	}
	var writers []io.Writer
	for _, digest := range r.hashes {
		writers = append(writers, digest)
	}
	r.Reader = io.TeeReader(limit, io.MultiWriter(writers...))
	return r
}

func (r indexedReader) mismatch(entry PackageIndexEntry) string {
	if r.remaining.N != 1 {
		return "size"
	}
	for _, name := range []string{"SHA512", "BLAKE2B"} {
		if h := r.hashes[name]; h != nil && !strings.EqualFold(entry[name], hex.EncodeToString(h.Sum(nil))) {
			return name
		}
	}
	return ""
}

// VerifiedCachedPackage is read-only. A missing or stale file returns nil,
// nil. Once the file matches the index, downloading those same bytes cannot
// fix invalid metadata or an untrusted signature, so report that failure.
func VerifiedCachedPackage(ctx context.Context, root string, entry PackageIndexEntry, policy GPKGPolicy) (*BinPkgInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	want, err := PackageInfoFromIndex(entry, root)
	if err != nil {
		return nil, err
	}
	if err := rejectSymlinkParents(root, want.Path); err != nil {
		return nil, err
	}
	tree, err := os.OpenRoot(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	name := entry["PATH"]
	st, err := tree.Lstat(name)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("binpkg: cache path %q is not a regular file", want.Path)
	}
	if st.Size() != want.Size {
		return nil, nil
	}
	file, err := tree.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if err := sameCachedFile(st, file.Stat); err != nil {
		return nil, err
	}
	r := newIndexedReader(ctx, file, want.Size, entry)
	var pkg *GPKG
	var parseErr error
	if IsGPKG(name) {
		// Verify the Manifest and the outer index in one streaming pass.
		pkg, _, parseErr = readGPKGStream(ctx, r, want.Path, want.Size, policy, false, "")
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.mismatch(entry) != "" {
		return nil, nil
	}
	if parseErr != nil {
		return nil, parseErr
	}
	info, err := indexedArchiveInfo(file, want, pkg, policy)
	if err != nil {
		return nil, err
	}
	if err := validateIndexedArchive(info, entry); err != nil {
		return nil, err
	}
	if err := sameCachedFile(st, func() (os.FileInfo, error) { return os.Lstat(want.Path) }); err != nil {
		return nil, err
	}
	return info, ctx.Err()
}

func sameCachedFile(before os.FileInfo, stat func() (os.FileInfo, error)) error {
	after, err := stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return fmt.Errorf("binpkg: cached archive %q changed during verification", before.Name())
	}
	return nil
}

func indexedArchiveInfo(file *os.File, want *BinPkgInfo, pkg *GPKG, policy GPKGPolicy) (*BinPkgInfo, error) {
	if pkg != nil {
		return pkg.Info()
	}
	if policy.RequireSignature {
		return nil, fmt.Errorf("binpkg: signature required, legacy XPAK cannot provide a signed GPKG Manifest")
	}
	return readXPAKInfo(file, want.Path, want.Size)
}

// Keep staging and publication in the same pinned cache directory.
func indexedDirectory(root, relative string) (*os.Root, error) {
	if err := os.MkdirAll(root, 0755); err != nil {
		return nil, err
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	dir := filepath.Dir(relative)
	if err := tree.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	return tree.OpenRoot(dir)
}
