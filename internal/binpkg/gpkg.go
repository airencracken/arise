package binpkg

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/imagepolicy"
	"github.com/klauspost/compress/zstd"
	"golang.org/x/crypto/blake2b"
)

const (
	GPKGVersion            = "gpkg-1"
	maxGPKGContainerMember = 64 << 30
	maxGPKGMetadataBytes   = 64 << 20
	maxGPKGManifestBytes   = 16 << 20
)

type GPKGSignatureVerifier func(context.Context, []byte) ([]byte, error)

type GPKGPolicy struct {
	RequireSignature bool
	VerifyManifest   GPKGSignatureVerifier
	Extraction       ExtractionPolicy
}

func GPGVManifestVerifier(keyring string) GPKGSignatureVerifier {
	return func(ctx context.Context, signed []byte) ([]byte, error) {
		if keyring == "" || !filepath.IsAbs(keyring) {
			return nil, fmt.Errorf("trusted GPG keyring path must be absolute")
		}
		info, err := os.Stat(keyring)
		if err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("trusted GPG keyring is unavailable")
		}
		command := exec.CommandContext(ctx, "gpgv", "--keyring", keyring, "-")
		command.Stdin = bytes.NewReader(signed)
		if output, err := command.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("gpgv rejected Manifest: %w: %s", err, strings.TrimSpace(string(output)))
		}
		return extractClearSignedPayload(signed)
	}
}

type GPKG struct {
	size       int64
	Path       string
	Prefix     string
	Metadata   map[string][]byte
	ImageName  string
	ImageCodec string
	Signed     bool
}

type GPKGCreateRequest struct {
	Builder      *imagepolicy.Builder
	OnNotice     func(class, message string)
	Path         string
	Basename     string
	ImageRoot    string
	Metadata     map[string][]byte
	ModTime      time.Time
	SignManifest func(context.Context, []byte) ([]byte, error)
}

func CreateInstalledGPKG(ctx context.Context, vdbEntryPath, rootDir, packageDir string) (string, error) {
	meta, err := readVDBMetadata(vdbEntryPath)
	if err != nil {
		return "", err
	}
	entries, err := parseContents(filepath.Join(vdbEntryPath, "CONTENTS"), rootDir)
	if err != nil {
		return "", fmt.Errorf("binpkg: parse installed CONTENTS for GPKG: %w", err)
	}
	entries, err = installedCaptureEntries(rootDir, entries)
	if err != nil {
		return "", err
	}
	category, pf, packageName := meta["CATEGORY"], meta["PF"], meta["PACKAGE"]
	if err := validatePackagePathComponent(category); err != nil {
		return "", err
	}
	if err := validatePackagePathComponent(pf); err != nil {
		return "", err
	}
	if err := validatePackagePathComponent(packageName); err != nil {
		return "", err
	}
	metadata := make(map[string][]byte)
	vdbFiles, err := os.ReadDir(vdbEntryPath)
	if err != nil {
		return "", err
	}
	for _, entry := range vdbFiles {
		if entry.IsDir() {
			continue
		}
		if filepath.Base(entry.Name()) != entry.Name() {
			return "", fmt.Errorf("binpkg: invalid VDB metadata name %q", entry.Name())
		}
		data, err := os.ReadFile(filepath.Join(vdbEntryPath, entry.Name()))
		if err != nil {
			return "", err
		}
		metadata[entry.Name()] = data
	}
	// GPKG consumers need explicit identity even for a pkgcore VDB.
	for _, key := range []string{"CATEGORY", "PF"} {
		if _, present := metadata[key]; !present {
			metadata[key] = []byte(meta[key] + "\n")
		}
	}
	outDir := filepath.Join(packageDir, category, packageName)
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return "", err
	}
	basename := pf
	if meta["BUILD_ID"] != "" {
		basename += "-" + meta["BUILD_ID"]
	}
	outPath := filepath.Join(outDir, basename+".gpkg.tar")
	return outPath, createGPKGFromImageArchive(ctx, GPKGCreateRequest{
		Path: outPath, Basename: basename, Metadata: metadata, ModTime: time.Unix(0, 0).UTC(),
	}, func(w io.Writer, _ os.FileInfo) error {
		return writeInstalledGPKGImage(ctx, w, rootDir, entries)
	})
}

type gpkgManifestRecord struct {
	Name    string
	Size    int64
	SHA512  string
	BLAKE2B string
}

type gpkgMember struct {
	Name    string
	Base    string
	Size    int64
	SHA512  string
	BLAKE2B string
}

func IsGPKG(path string) bool {
	return strings.HasSuffix(path, ".gpkg.tar")
}

func ReadGPKG(ctx context.Context, path string) (*GPKG, error) {
	return ReadGPKGWithPolicy(ctx, path, GPKGPolicy{Extraction: DefaultExtractionPolicy})
}

func ReadMetadata(ctx context.Context, path string) (map[string][]byte, error) {
	if IsGPKG(path) {
		pkg, err := ReadGPKG(ctx, path)
		if err != nil {
			return nil, err
		}
		return pkg.Metadata, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	values, err := readXPAKMetadata(file, info.Size())
	if err != nil {
		return nil, err
	}
	result := make(map[string][]byte, len(values))
	for key, value := range values {
		result[key] = []byte(value)
	}
	return result, nil
}

func ReadGPKGWithPolicy(ctx context.Context, path string, policy GPKGPolicy) (*GPKG, error) {
	pkg, _, err := readVerifiedGPKG(ctx, path, policy, false, "")
	return pkg, err
}

// Capture metadata and, for extraction, the compressed image while hashing the
// container. Nothing consumes these bytes until the manifest has been verified.
func readVerifiedGPKG(ctx context.Context, path string, policy GPKGPolicy, captureImage bool, scratch string) (pkg *GPKG, image *os.File, returnErr error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	return readGPKGStream(ctx, file, path, stat.Size(), policy, captureImage, scratch)
}

func readGPKGStream(ctx context.Context, source io.Reader, path string, size int64, policy GPKGPolicy, captureImage bool, scratch string) (pkg *GPKG, image *os.File, returnErr error) {
	if policy.Extraction.MaxEntries == 0 {
		policy.Extraction = DefaultExtractionPolicy
	}
	defer func() {
		if returnErr != nil && image != nil {
			image.Close()
		}
	}()
	var metadataBlob bytes.Buffer
	var metadataName, metadataCodec, imageName, imageCodec string
	capture := func(header *tar.Header) (io.Writer, error) {
		base, codec, ok := parseGPKGInnerName(filepath.Base(header.Name))
		if !ok {
			return nil, nil
		}
		switch base {
		case "metadata":
			if metadataName != "" {
				return nil, fmt.Errorf("binpkg: GPKG contains multiple metadata archives")
			}
			if header.Size > maxGPKGMetadataBytes {
				return nil, fmt.Errorf("binpkg: GPKG metadata exceeds limits")
			}
			metadataName, metadataCodec = header.Name, codec
			return &metadataBlob, nil
		case "image":
			if imageName != "" {
				return nil, fmt.Errorf("binpkg: GPKG contains multiple image archives")
			}
			imageName, imageCodec = header.Name, codec
			if captureImage {
				var err error
				image, err = os.CreateTemp(scratch, "arise-gpkg-image-*")
				if err != nil {
					return nil, err
				}
				// Keep the verified copy private and independent of all pathnames.
				if err := os.Remove(image.Name()); err != nil {
					return nil, err
				}
				return image, nil
			}
		}
		return nil, nil
	}
	_, prefix, _, signed, err := inspectGPKG(ctx, source, policy, capture)
	if err != nil {
		return nil, image, err
	}
	if metadataName == "" || imageName == "" {
		return nil, image, fmt.Errorf("binpkg: GPKG is missing its metadata or image archive")
	}
	metadata, err := decodeGPKGMetadata(ctx, &metadataBlob, metadataCodec)
	if err != nil {
		return nil, image, err
	}
	return &GPKG{
		Path: path, size: size, Prefix: prefix, Metadata: metadata,
		ImageName: imageName, ImageCodec: imageCodec, Signed: signed,
	}, image, nil
}

func decodeGPKGMetadata(ctx context.Context, blob io.Reader, codec string) (map[string][]byte, error) {
	metadataReader, closeReader, err := decodeArchiveReader(ctx, blob, codec)
	if err != nil {
		return nil, err
	}
	metadata, metadataErr := readGPKGMetadata(metadataReader)
	if err := finishArchive(metadataReader, closeReader, metadataErr); err != nil {
		return nil, err
	}
	if _, err := gpkgEAPI(metadata); err != nil {
		return nil, err
	}
	return metadata, nil
}

func ExtractGPKG(ctx context.Context, path, destination string, policy GPKGPolicy) error {
	return ExtractMatchingGPKG(ctx, path, destination, policy, nil)
}

// ExtractMatchingGPKG binds signed hooks and metadata to the same capture as
// the image. A concurrent cache refresh must not mix two valid packages.
func ExtractMatchingGPKG(ctx context.Context, path, destination string, policy GPKGPolicy, expected map[string][]byte) error {
	capture, err := CaptureGPKG(ctx, path, "", policy)
	if err != nil {
		return err
	}
	defer capture.Close()
	if expected != nil && !maps.EqualFunc(expected, capture.Metadata, bytes.Equal) {
		return fmt.Errorf("binpkg: GPKG metadata changed before extraction")
	}
	return capture.Extract(ctx, destination)
}

// CapturedGPKG pins the metadata and compressed image from one verification.
// It owns an unlinked scratch file. Call Close even if selection fails.
type CapturedGPKG struct {
	*GPKG
	image      *os.File
	extraction ExtractionPolicy
}

func CaptureGPKG(ctx context.Context, path, scratch string, policy GPKGPolicy) (*CapturedGPKG, error) {
	if policy.Extraction.MaxEntries == 0 {
		policy.Extraction = DefaultExtractionPolicy
	}
	pkg, file, err := readVerifiedGPKG(ctx, path, policy, true, scratch)
	if err != nil {
		return nil, err
	}
	return &CapturedGPKG{GPKG: pkg, image: file, extraction: policy.Extraction}, nil
}

func (c *CapturedGPKG) Close() error {
	return c.image.Close()
}

func (c *CapturedGPKG) Extract(ctx context.Context, destination string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := c.image.Seek(0, io.SeekStart); err != nil {
		return err
	}
	reader, closeReader, err := decodeArchiveReader(ctx, gpkgReader{ctx, c.image}, c.ImageCodec)
	if err != nil {
		return err
	}
	extractErr := untarPrefixed(reader, destination, c.extraction, "image")
	return finishArchive(reader, closeReader, extractErr)
}

func inspectGPKG(ctx context.Context, source io.Reader, policy GPKGPolicy, captureMember func(*tar.Header) (io.Writer, error)) ([]gpkgMember, string, map[string]gpkgManifestRecord, bool, error) {
	tr := tar.NewReader(source)
	seen := make(map[string]struct{})
	var members []gpkgMember
	var prefix string
	var manifestData []byte
	versionSeen := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, "", nil, false, err
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", nil, false, fmt.Errorf("binpkg: read GPKG container: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return nil, "", nil, false, fmt.Errorf("binpkg: GPKG outer member %q is not a regular file", hdr.Name)
		}
		clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(hdr.Name)))
		parts := strings.Split(clean, "/")
		if clean != hdr.Name || len(parts) != 2 || parts[0] == "." || parts[0] == ".." || parts[1] == "" {
			return nil, "", nil, false, fmt.Errorf("binpkg: invalid GPKG outer path %q", hdr.Name)
		}
		if prefix == "" {
			prefix = parts[0]
		} else if prefix != parts[0] {
			return nil, "", nil, false, fmt.Errorf("binpkg: GPKG outer members do not share one prefix")
		}
		if _, exists := seen[hdr.Name]; exists {
			return nil, "", nil, false, fmt.Errorf("binpkg: duplicate GPKG outer member %q", hdr.Name)
		}
		seen[hdr.Name] = struct{}{}
		if hdr.Size < 0 || hdr.Size > maxGPKGContainerMember {
			return nil, "", nil, false, fmt.Errorf("binpkg: GPKG outer member %q exceeds limits", hdr.Name)
		}
		shaHash := sha512.New()
		blakeHash, _ := blake2b.New512(nil)
		var capture bytes.Buffer
		writer := io.MultiWriter(shaHash, blakeHash)
		captured, err := captureMember(hdr)
		if err != nil {
			return nil, "", nil, false, err
		}
		if captured != nil {
			writer = io.MultiWriter(writer, captured)
		}
		if parts[1] == "Manifest" {
			if hdr.Size > maxGPKGManifestBytes {
				return nil, "", nil, false, fmt.Errorf("binpkg: GPKG Manifest exceeds limits")
			}
			writer = io.MultiWriter(shaHash, blakeHash, &capture)
		}
		if _, err := io.CopyN(writer, gpkgReader{ctx, tr}, hdr.Size); err != nil {
			return nil, "", nil, false, fmt.Errorf("binpkg: read GPKG member %q: %w", hdr.Name, err)
		}
		if parts[1] == GPKGVersion {
			versionSeen = true
		}
		if parts[1] == "Manifest" {
			manifestData = capture.Bytes()
			continue
		}
		members = append(members, gpkgMember{
			Name: hdr.Name, Base: parts[1], Size: hdr.Size,
			SHA512:  hex.EncodeToString(shaHash.Sum(nil)),
			BLAKE2B: hex.EncodeToString(blakeHash.Sum(nil)),
		})
	}
	if !versionSeen || manifestData == nil {
		return nil, "", nil, false, fmt.Errorf("binpkg: GPKG lacks gpkg-1 or Manifest")
	}
	plainManifest, signed, err := verifyGPKGManifest(ctx, manifestData, policy)
	if err != nil {
		return nil, "", nil, false, err
	}
	records, err := parseGPKGManifest(plainManifest)
	if err != nil {
		return nil, "", nil, false, err
	}
	for _, member := range members {
		record, exists := records[member.Base]
		if !exists || !record.matches(member) {
			return nil, "", nil, false, fmt.Errorf("binpkg: GPKG Manifest mismatch for %s", member.Base)
		}
		delete(records, member.Base)
	}
	if len(records) != 0 {
		return nil, "", nil, false, fmt.Errorf("binpkg: GPKG Manifest references missing members")
	}
	return members, prefix, records, signed, nil
}

func (r gpkgManifestRecord) matches(m gpkgMember) bool {
	return r.Size == m.Size && (r.SHA512 != "" || r.BLAKE2B != "") &&
		(r.SHA512 == "" || strings.EqualFold(r.SHA512, m.SHA512)) &&
		(r.BLAKE2B == "" || strings.EqualFold(r.BLAKE2B, m.BLAKE2B))
}

func verifyGPKGManifest(ctx context.Context, data []byte, policy GPKGPolicy) ([]byte, bool, error) {
	signed := bytes.Contains(data, []byte("-----BEGIN PGP SIGNED MESSAGE-----"))
	if !signed {
		if policy.RequireSignature {
			return nil, false, fmt.Errorf("binpkg: GPKG signature is required")
		}
		return data, false, nil
	}
	if policy.VerifyManifest == nil {
		if policy.RequireSignature {
			return nil, true, fmt.Errorf("binpkg: no GPKG signature verifier is configured")
		}
		plain, err := extractClearSignedPayload(data)
		return plain, true, err
	}
	plain, err := policy.VerifyManifest(ctx, data)
	if err != nil {
		return nil, true, fmt.Errorf("binpkg: verify GPKG Manifest signature: %w", err)
	}
	return plain, true, nil
}

func extractClearSignedPayload(data []byte) ([]byte, error) {
	start := bytes.Index(data, []byte("\n\n"))
	end := bytes.Index(data, []byte("\n-----BEGIN PGP SIGNATURE-----"))
	if start < 0 || end < 0 || end <= start+2 {
		return nil, fmt.Errorf("binpkg: malformed clear-signed GPKG Manifest")
	}
	lines := bytes.Split(data[start+2:end], []byte("\n"))
	for index, line := range lines {
		if bytes.HasPrefix(line, []byte("- ")) {
			lines[index] = line[2:]
		}
	}
	return bytes.Join(lines, []byte("\n")), nil
}

func parseGPKGManifest(data []byte) (map[string]gpkgManifestRecord, error) {
	records := make(map[string]gpkgManifestRecord)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), maxGPKGManifestBytes)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 {
			continue
		}
		if len(fields) < 5 || fields[0] != "DATA" || strings.ContainsAny(fields[1], `/\`+"\x00") {
			return nil, fmt.Errorf("binpkg: invalid GPKG Manifest record")
		}
		if _, exists := records[fields[1]]; exists {
			return nil, fmt.Errorf("binpkg: duplicate GPKG Manifest record")
		}
		size, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil || size < 0 {
			return nil, fmt.Errorf("binpkg: invalid GPKG Manifest size")
		}
		record := gpkgManifestRecord{Name: fields[1], Size: size}
		seenDigests := make(map[string]struct{})
		if (len(fields)-3)%2 != 0 {
			return nil, fmt.Errorf("binpkg: invalid GPKG Manifest digest fields")
		}
		for index := 3; index < len(fields); index += 2 {
			if _, exists := seenDigests[fields[index]]; exists {
				return nil, fmt.Errorf("binpkg: duplicate GPKG Manifest digest")
			}
			seenDigests[fields[index]] = struct{}{}
			switch fields[index] {
			case "SHA512":
				if decoded, err := hex.DecodeString(fields[index+1]); err != nil || len(decoded) != sha512.Size {
					return nil, fmt.Errorf("binpkg: invalid GPKG SHA512 digest")
				}
				record.SHA512 = fields[index+1]
			case "BLAKE2B":
				if decoded, err := hex.DecodeString(fields[index+1]); err != nil || len(decoded) != blake2b.Size {
					return nil, fmt.Errorf("binpkg: invalid GPKG BLAKE2B digest")
				}
				record.BLAKE2B = fields[index+1]
			}
		}
		records[record.Name] = record
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("binpkg: read GPKG Manifest: %w", err)
	}
	return records, nil
}

func parseGPKGInnerName(name string) (string, string, bool) {
	codecs := []struct{ suffix, codec string }{
		{".tar", ""}, {".tar.gz", "gzip"}, {".tar.bz2", "bzip2"},
		{".tar.xz", "xz"}, {".tar.zst", "zstd"}, {".tar.lz4", "lz4"},
		{".tar.lz", "lzip"}, {".tar.lzo", "lzop"},
	}
	for _, item := range codecs {
		if strings.HasSuffix(name, item.suffix) {
			return strings.TrimSuffix(name, item.suffix), item.codec, true
		}
	}
	return "", "", false
}

func decodeArchiveReader(ctx context.Context, source io.Reader, codec string) (io.Reader, func() error, error) {
	switch codec {
	case "":
		return source, func() error { return nil }, nil
	case "gzip":
		reader, err := gzip.NewReader(source)
		if err != nil {
			return nil, nil, err
		}
		return reader, reader.Close, nil
	case "bzip2":
		return bzip2.NewReader(source), func() error { return nil }, nil
	case "zstd":
		reader, err := zstd.NewReader(source, zstd.WithDecoderMaxMemory(uint64(DefaultExtractionPolicy.MaxTotalBytes)))
		if err != nil {
			return nil, nil, err
		}
		return reader, func() error { reader.Close(); return nil }, nil
	case "xz", "lz4", "lzip", "lzop":
		commands := map[string][]string{
			"xz": {"xz", "-d", "-c"}, "lz4": {"lz4", "-d", "-c"},
			"lzip": {"lzip", "-d", "-c"}, "lzop": {"lzop", "-d", "-c"},
		}
		arguments := commands[codec]
		command := exec.CommandContext(ctx, arguments[0], arguments[1:]...)
		command.Stdin = source
		output, err := command.StdoutPipe()
		if err != nil {
			return nil, nil, err
		}
		if err := command.Start(); err != nil {
			return nil, nil, err
		}
		return output, func() error {
			// A rejected archive may have left the child blocked writing output.
			_ = output.Close()
			return command.Wait()
		}, nil
	default:
		return nil, nil, fmt.Errorf("binpkg: unsupported GPKG compression %q", codec)
	}
}

func readGPKGMetadata(reader io.Reader) (map[string][]byte, error) {
	tr := tar.NewReader(io.LimitReader(reader, maxGPKGMetadataBytes+1))
	metadata := make(map[string][]byte)
	var total int64
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("binpkg: read GPKG metadata archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return nil, fmt.Errorf("binpkg: GPKG metadata member %q is not a regular file", hdr.Name)
		}
		if !strings.HasPrefix(hdr.Name, "metadata/") {
			return nil, fmt.Errorf("binpkg: invalid GPKG metadata path %q", hdr.Name)
		}
		name := strings.TrimPrefix(hdr.Name, "metadata/")
		if name == "" || filepath.Base(name) != name || strings.ContainsAny(name, `/\`+"\x00") {
			return nil, fmt.Errorf("binpkg: unsafe GPKG metadata path %q", hdr.Name)
		}
		if _, exists := metadata[name]; exists {
			return nil, fmt.Errorf("binpkg: duplicate GPKG metadata %q", name)
		}
		if hdr.Size < 0 || total > maxGPKGMetadataBytes-hdr.Size {
			return nil, fmt.Errorf("binpkg: GPKG metadata exceeds limits")
		}
		data, err := io.ReadAll(io.LimitReader(tr, hdr.Size))
		if err != nil || int64(len(data)) != hdr.Size {
			return nil, fmt.Errorf("binpkg: read GPKG metadata %q: %w", name, err)
		}
		total += hdr.Size
		metadata[name] = data
	}
	return metadata, nil
}

// Tar EOF can precede a codec checksum, a truncated trailer, or an external
// decoder failure. Accept bounded zero padding and finish the stream before
// treating extraction as successful. Abort promptly on any extraction error.
func finishArchive(reader io.Reader, closeReader func() error, archiveErr error) error {
	if archiveErr == nil {
		archiveErr = checkArchivePadding(reader)
	}
	closeErr := closeReader()
	if archiveErr != nil {
		return archiveErr
	}
	return closeErr
}

func checkArchivePadding(reader io.Reader) error {
	const maxPadding = 1 << 20
	var buf [8192]byte
	for total := 0; total <= maxPadding; {
		n, err := reader.Read(buf[:])
		total += n
		if total > maxPadding || len(bytes.Trim(buf[:n], "\x00")) != 0 {
			return fmt.Errorf("binpkg: invalid trailing data after tar archive")
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("binpkg: finish compressed archive: %w", err)
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	return nil
}

// Rewrite only the names. Preserve the original header and stream the file
// directly into the regular extractor without repacking a second tar.
func stripImagePrefix(hdr *tar.Header, prefix string) error {
	name, ok := strings.CutPrefix(hdr.Name, prefix)
	if !ok {
		return fmt.Errorf("binpkg: GPKG image path %q lacks image prefix", hdr.Name)
	}
	hdr.Name = name
	if hdr.Typeflag == tar.TypeLink {
		target, ok := strings.CutPrefix(hdr.Linkname, prefix)
		if !ok {
			return fmt.Errorf("binpkg: GPKG hardlink %q escapes image prefix", hdr.Name)
		}
		hdr.Linkname = target
	}
	return nil
}

func CreateGPKG(ctx context.Context, request GPKGCreateRequest) error {
	if request.Path == "" || request.ImageRoot == "" || request.Basename == "" ||
		filepath.Base(request.Basename) != request.Basename || strings.ContainsAny(request.Basename, `/\`+"\x00") {
		return fmt.Errorf("binpkg: invalid GPKG creation request")
	}
	if _, err := gpkgEAPI(request.Metadata); err != nil {
		return err
	}
	if request.ModTime.IsZero() {
		request.ModTime = time.Unix(0, 0).UTC()
	}
	return createGPKGFromImageArchive(ctx, request, func(w io.Writer, output os.FileInfo) error {
		return writeGPKGImage(ctx, w, request, output)
	})
}

func createGPKGFromImageArchive(ctx context.Context, request GPKGCreateRequest, writeImage func(io.Writer, os.FileInfo) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if request.Path == "" || request.Basename == "" || filepath.Base(request.Basename) != request.Basename ||
		strings.ContainsAny(request.Basename, `/\`+"\x00") {
		return fmt.Errorf("binpkg: invalid GPKG creation request")
	}
	if _, err := gpkgEAPI(request.Metadata); err != nil {
		return err
	}
	if request.ModTime.IsZero() {
		request.ModTime = time.Unix(0, 0).UTC()
	}
	metadata, err := buildGPKGMetadataArchive(request.Metadata, request.ModTime)
	if err != nil {
		return err
	}
	metadata, err = compressGPKGZstd(metadata)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(request.Path), 0755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(request.Path), "."+filepath.Base(request.Path)+".tmp-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	published := false
	defer func() {
		if !published {
			_ = temporary.Close()
			_ = os.Remove(temporaryPath)
		}
	}()
	tw := tar.NewWriter(temporary)
	var manifest bytes.Buffer
	writeMember := func(name string, data []byte) error {
		if err := tw.WriteHeader(gpkgHeader(request, name, int64(len(data)))); err != nil {
			return err
		}
		if _, err := tw.Write(data); err != nil {
			return err
		}
		if name != "Manifest" {
			fmt.Fprintf(&manifest, "DATA %s %d SHA512 %x BLAKE2B %x\n", name, len(data), sha512.Sum512(data), blake2b.Sum512(data))
		}
		return nil
	}
	if err := writeMember(GPKGVersion, nil); err != nil {
		return err
	}
	if err := writeMember("metadata.tar.zst", metadata); err != nil {
		return err
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if err := streamGPKGImage(ctx, temporary, request, writeImage, &manifest); err != nil {
		return err
	}
	manifestData := manifest.Bytes()
	if request.SignManifest != nil {
		manifestData, err = request.SignManifest(ctx, manifestData)
		if err != nil {
			return fmt.Errorf("binpkg: sign GPKG Manifest: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := writeMember("Manifest", manifestData); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := temporary.Sync(); err != nil {
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, request.Path); err != nil {
		return err
	}
	published = true
	return syncBinpkgDirectory(filepath.Dir(request.Path))
}

func gpkgHeader(req GPKGCreateRequest, name string, size int64) *tar.Header {
	path := req.Basename + "/" + name
	format := tar.FormatUSTAR
	if len(path) > 100 || size >= 1<<33 {
		format = tar.FormatGNU
	}
	return &tar.Header{Name: path, Typeflag: tar.TypeReg, Mode: 0644, Size: size, ModTime: req.ModTime, Format: format}
}

// The outer tar needs a size before the first compressed byte. Reserve just
// its header in the unpublished file, stream and hash the compressed image,
// then replace the header in place. The caller flushes before this member
// and resumes at the next 512-byte boundary.
func streamGPKGImage(ctx context.Context, file *os.File, req GPKGCreateRequest, writeImage func(io.Writer, os.FileInfo) error, manifest io.Writer) error {
	const name = "image.tar.zst"
	output, err := file.Stat()
	if err != nil {
		return err
	}
	offset, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if err := tar.NewWriter(file).WriteHeader(gpkgHeader(req, name, 0)); err != nil {
		return err
	}
	start, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	sha := sha512.New()
	blake, _ := blake2b.New512(nil)
	encoder, err := zstd.NewWriter(io.MultiWriter(file, sha, blake), zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		return err
	}
	if err := writeImage(encoder, output); err != nil {
		_ = encoder.Close()
		return err
	}
	if err := encoder.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	end, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	size := end - start
	if size <= 0 || size > maxGPKGContainerMember {
		return fmt.Errorf("binpkg: invalid compressed image size %d", size)
	}
	var header bytes.Buffer
	if err := tar.NewWriter(&header).WriteHeader(gpkgHeader(req, name, size)); err != nil {
		return err
	}
	if int64(header.Len()) != start-offset {
		return fmt.Errorf("binpkg: image header length changed during compression")
	}
	if _, err := file.WriteAt(header.Bytes(), offset); err != nil {
		return err
	}
	if pad := (512 - size%512) % 512; pad != 0 {
		if _, err := file.Write(make([]byte, pad)); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(manifest, "DATA %s %d SHA512 %x BLAKE2B %x\n", name, size, sha.Sum(nil), blake.Sum(nil))
	return err
}

func compressGPKGZstd(data []byte) ([]byte, error) {
	var output bytes.Buffer
	writer, err := zstd.NewWriter(&output, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		return nil, err
	}
	if _, err := writer.Write(data); err != nil {
		writer.Close()
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func syncBinpkgDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	syncErr := directory.Sync()
	closeErr := directory.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func buildGPKGMetadataArchive(metadata map[string][]byte, modTime time.Time) ([]byte, error) {
	var result bytes.Buffer
	tw := tar.NewWriter(&result)
	names := make([]string, 0, len(metadata))
	for name := range metadata {
		if filepath.Base(name) != name || name == "" || strings.ContainsAny(name, `/\`+"\x00") {
			return nil, fmt.Errorf("binpkg: invalid GPKG metadata name %q", name)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		data := metadata[name]
		if err := tw.WriteHeader(&tar.Header{
			Name: "metadata/" + name, Mode: 0644, Size: int64(len(data)),
			Typeflag: tar.TypeReg, ModTime: modTime, Format: tar.FormatUSTAR,
		}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return result.Bytes(), nil
}

func writeGPKGImage(ctx context.Context, w io.Writer, request GPKGCreateRequest, output os.FileInfo) error {
	root := request.ImageRoot
	eapi := strings.TrimSuffix(string(request.Metadata["EAPI"]), "\n")
	tw := tar.NewWriter(w)
	type inodeKey struct {
		dev uint64
		ino uint64
	}
	hardlinks := make(map[inodeKey]string)
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// The unpublished archive can live below ImageRoot. Skip it even
		// when the output directory was reached via a symlink.
		if os.SameFile(info, output) {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		name := "image"
		if relative != "." {
			name += "/" + filepath.ToSlash(relative)
		}
		link := ""
		if info.Mode()&os.ModeSymlink != 0 {
			link, err = os.Readlink(path)
			if err != nil {
				return err
			}
		}
		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		hdr.Name, hdr.Format = name, tar.FormatPAX
		// The archive timestamp applies to generated headers. Regular files
		// must retain their image mtimes, including fractional seconds.
		if !info.Mode().IsRegular() {
			hdr.ModTime = request.ModTime
		}
		if info.IsDir() || info.Mode().IsRegular() {
			uid, gid := request.Builder.Ownership(hdr.Uid, hdr.Gid)
			if uid != hdr.Uid {
				hdr.Uid, hdr.Uname = uid, "root"
			}
			if gid != hdr.Gid {
				hdr.Gid, hdr.Gname = gid, "root"
			}
		}
		if info.Mode()&os.ModeSymlink != 0 {
			hdr.Linkname = imagepolicy.SymlinkTarget(root, link, eapi)
			if hdr.Linkname != link && request.OnNotice != nil {
				request.OnNotice("QA", fmt.Sprintf("Rewriting symlink %q from %q to %q", relative, link, hdr.Linkname))
			}
		}
		// FileInfoHeader imports host atime/ctime on Unix. Reading the image can
		// update atime between otherwise identical builds, and ctime is not a
		// reproducible input. Neither timestamp describes package payload state.
		hdr.AccessTime, hdr.ChangeTime = time.Time{}, time.Time{}
		if info.Mode().IsRegular() {
			if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Nlink > 1 {
				key := inodeKey{dev: uint64(stat.Dev), ino: stat.Ino}
				if first, exists := hardlinks[key]; exists {
					hdr.Typeflag, hdr.Linkname, hdr.Size = tar.TypeLink, first, 0
				} else {
					hardlinks[key] = name
				}
			}
		}
		if err := addFilesystemMetadata(hdr, path, info.Mode()&os.ModeSymlink != 0); err != nil {
			return err
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.Mode().IsRegular() && hdr.Typeflag != tar.TypeLink {
			file, err := os.Open(path)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(tw, gpkgReader{ctx, file})
			closeErr := file.Close()
			if copyErr != nil {
				return copyErr
			}
			return closeErr
		}
		return nil
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

func writeInstalledGPKGImage(ctx context.Context, w io.Writer, root string, entries []contentEntry) error {
	tw := tar.NewWriter(w)
	if err := tw.WriteHeader(&tar.Header{
		Name: "image", Typeflag: tar.TypeDir, Mode: 0755, ModTime: time.Unix(0, 0), Format: tar.FormatUSTAR,
	}); err != nil {
		return err
	}
	type inodeKey struct {
		dev uint64
		ino uint64
	}
	hardlinks := make(map[inodeKey]string)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		archivePath, sourcePath, err := installedContentPath(root, entry.Path)
		if err != nil {
			return err
		}
		if err := rejectSymlinkParents(root, sourcePath); err != nil {
			return err
		}
		info, err := os.Lstat(sourcePath)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		link := ""
		if info.Mode()&os.ModeSymlink != 0 {
			link, err = os.Readlink(sourcePath)
			if err != nil {
				return err
			}
			if entry.Type != "sym" || link != entry.Target {
				return fmt.Errorf("binpkg: installed symlink %s changed", entry.Path)
			}
		}
		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		hdr.Name, hdr.Format = "image/"+archivePath, tar.FormatPAX
		// Access and change timestamps are host observations, not package
		// payload identity, and can change merely because this builder reads the
		// file. Preserve the installed mtime but omit both volatile timestamps.
		hdr.AccessTime, hdr.ChangeTime = time.Time{}, time.Time{}
		if info.Mode().IsRegular() {
			if entry.Type != "obj" {
				return fmt.Errorf("binpkg: installed path %s changed type", entry.Path)
			}
			if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Nlink > 1 {
				key := inodeKey{dev: uint64(stat.Dev), ino: stat.Ino}
				if first, exists := hardlinks[key]; exists {
					hdr.Typeflag, hdr.Linkname, hdr.Size = tar.TypeLink, first, 0
				} else {
					hardlinks[key] = hdr.Name
				}
			}
		} else if info.IsDir() && entry.Type != "dir" {
			return fmt.Errorf("binpkg: installed path %s changed type", entry.Path)
		} else if info.Mode()&os.ModeSymlink != 0 && entry.Type != "sym" {
			return fmt.Errorf("binpkg: installed path %s changed type", entry.Path)
		}
		if err := addFilesystemMetadata(hdr, sourcePath, info.Mode()&os.ModeSymlink != 0); err != nil {
			return err
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.Mode().IsRegular() && hdr.Typeflag != tar.TypeLink {
			file, err := os.Open(sourcePath)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(tw, gpkgReader{ctx, file})
			closeErr := file.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		}
	}
	return tw.Close()
}

// Check cancellation even during a single large payload file.
type gpkgReader struct {
	ctx    context.Context
	source io.Reader
}

func (r gpkgReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(b)
}
