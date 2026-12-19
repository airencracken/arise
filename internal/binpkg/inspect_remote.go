package binpkg

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha512"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"golang.org/x/crypto/blake2b"
)

// InspectHostedMetadata authenticates just the metadata member against a
// trusted signed Manifest. It neither downloads nor validates the image.
// Never use this result in place of normal acquisition and preflight.
func InspectHostedMetadata(ctx context.Context, host string, entry PackageIndexEntry, keyring string) (*BinPkgInfo, int64, error) {
	expected, err := PackageInfoFromIndex(entry, "")
	if err != nil {
		return nil, 0, err
	}
	u, err := url.Parse(host)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, 0, fmt.Errorf("inspection requires a plain HTTPS binhost")
	}
	if !IsGPKG(expected.Path) || expected.Size > maxGPKGContainerMember {
		return nil, 0, fmt.Errorf("inspection requires a supported GPKG")
	}
	u.Path, u.RawPath = strings.TrimRight(u.Path, "/")+"/"+entry["PATH"], ""
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	r := metadataRanges{ctx: ctx, url: u.String(), size: expected.Size}
	info, err := r.inspect(expected.Path, SignaturePolicy(true, keyring))
	if err == nil {
		err = validateIndexedArchive(info, entry)
	}
	if err != nil {
		return nil, r.received, err
	}
	return info, r.received, nil
}

type metadataRanges struct {
	ctx            context.Context
	url            string
	size, received int64
}

// Never accept a whole-file fallback. Keep the number of requests, time,
// compressed metadata, and expanded metadata bounded independently.
func (r *metadataRanges) get(offset, count int64) ([]byte, error) {
	if count <= 0 || offset < 0 || count > r.size-offset || count > 8<<20-r.received {
		return nil, fmt.Errorf("GPKG inspection exceeds the archive or 8 MiB limit")
	}
	req, err := http.NewRequestWithContext(r.ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, err
	}
	span := fmt.Sprintf("%d-%d", offset, offset+count-1)
	req.Header.Set("Range", "bytes="+span)
	req.Header.Set("Accept-Encoding", "identity")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	want := fmt.Sprintf("bytes %s/%d", span, r.size)
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Range") != want || resp.Header.Get("Content-Encoding") != "" {
		return nil, fmt.Errorf("binhost did not return the requested byte range (HTTP %d)", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, count+1))
	r.received += int64(len(data))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != count {
		return nil, fmt.Errorf("unexpected GPKG range length")
	}
	return data, nil
}

type remoteMember struct {
	name, codec string
	start, size int64
}

type remoteLayout struct {
	metadata, manifest, image remoteMember
}

// Accept ordinary outer tar headers only. Never follow offsets supplied
// by extended headers or scan compressed image data for a Manifest marker.
func (r *metadataRanges) layout() (remoteLayout, error) {
	var layout remoteLayout
	var offset int64
	var prefix string
	seen := map[string]bool{}
	for range 12 {
		header, err := r.get(offset, 512)
		if err != nil {
			return layout, err
		}
		if bytes.Equal(header, make([]byte, 512)) {
			break
		}
		h, err := tar.NewReader(bytes.NewReader(header)).Next()
		if err != nil || h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > r.size-offset-512 {
			return layout, fmt.Errorf("invalid or unsupported GPKG outer header")
		}
		dir, name, ok := strings.Cut(h.Name, "/")
		if !ok || dir == "" || dir == "." || dir == ".." || name == "" || path.Base(name) != name || seen[name] || (prefix != "" && prefix != dir) {
			return layout, fmt.Errorf("invalid or duplicate GPKG member")
		}
		prefix, seen[name] = dir, true
		base, codec, _ := parseGPKGInnerName(name)
		m := remoteMember{name, codec, offset + 512, h.Size}
		switch {
		case name == "Manifest":
			layout.manifest = m
		case base == "metadata":
			if layout.metadata.name != "" {
				return layout, fmt.Errorf("duplicate metadata")
			}
			layout.metadata = m
		case base == "image":
			if layout.image.name != "" {
				return layout, fmt.Errorf("duplicate image")
			}
			layout.image = m
		}
		offset = m.start + ((m.size+511)/512)*512
	}
	if !seen[GPKGVersion] || layout.manifest.size == 0 || layout.metadata.size == 0 || layout.image.size == 0 {
		return layout, fmt.Errorf("incomplete GPKG layout")
	}
	return layout, nil
}

func (r *metadataRanges) inspect(filename string, policy GPKGPolicy) (*BinPkgInfo, error) {
	layout, err := r.layout()
	if err != nil {
		return nil, err
	}
	data, err := r.get(layout.manifest.start, layout.manifest.size)
	if err != nil {
		return nil, err
	}
	plain, _, err := verifyGPKGManifest(r.ctx, data, policy)
	if err != nil {
		return nil, err
	}
	records, err := parseGPKGManifest(plain)
	if err != nil {
		return nil, err
	}
	m := layout.metadata
	if records[m.name].Size != m.size || records[layout.image.name].Size != layout.image.size {
		return nil, fmt.Errorf("signed Manifest does not match GPKG layout")
	}
	blob, err := r.get(m.start, m.size)
	if err != nil {
		return nil, err
	}
	member := gpkgMember{Size: m.size, SHA512: fmt.Sprintf("%x", sha512.Sum512(blob)), BLAKE2B: fmt.Sprintf("%x", blake2b.Sum512(blob))}
	if !records[m.name].matches(member) {
		return nil, fmt.Errorf("signed metadata digest mismatch")
	}
	metadata, err := decodeGPKGMetadata(r.ctx, bytes.NewReader(blob), m.codec)
	if err != nil {
		return nil, err
	}
	pkg := GPKG{Path: filename, size: r.size, Metadata: metadata}
	return pkg.Info()
}
