package main

import (
	"archive/tar"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/testgpg"
	"github.com/airencracken/arise/internal/vdb"
)

func TestAuditInspect(t *testing.T) {
	db := cleanupFixture(t)
	if err := os.WriteFile(filepath.Join(db, "cat/client-1/CFLAGS"), []byte("-O2 -march=native"), 0600); err != nil {
		t.Fatal(err)
	}
	dir, image := t.TempDir(), t.TempDir()
	payload := make([]byte, 1<<20)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(image, "payload"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	key := testgpg.New(t, "inspect@example.invalid")
	keyring := filepath.Join(dir, "trusted.gpg")
	if err := os.WriteFile(keyring, key.Public, 0600); err != nil {
		t.Fatal(err)
	}
	meta := map[string][]byte{"CATEGORY": []byte("cat"), "PF": []byte("client-1"), "SLOT": []byte("0"), "EAPI": []byte("8"), "repository": []byte("gentoo"), "CFLAGS": []byte("-O2 -march=x86-64")}
	file := filepath.Join(dir, "client-1.gpkg.tar")
	if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: file, Basename: "client-1", ImageRoot: image, Metadata: meta, SignManifest: key.Sign}); err != nil {
		t.Fatal(err)
	}
	info, err := binpkg.ReadInfo(file)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := binpkg.NewPackageIndexEntry(file, dir, info, meta)
	if err != nil {
		t.Fatal(err)
	}
	delete(entry, "CFLAGS")
	idx := binpkg.PackagesIndex{Packages: []binpkg.PackageIndexEntry{entry}}
	index, err := idx.Encode(time.Unix(12345, 0))
	if err != nil {
		t.Fatal(err)
	}
	entry["USE"] = "unexpected"
	mismatch, err := idx.Encode(time.Unix(12345, 0))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	reader := bytes.NewReader(data)
	tr := tar.NewReader(reader)
	var start, end, metadata int64
	for {
		h, err := tr.Next()
		if err != nil {
			t.Fatal(err)
		}
		offset := int64(len(data) - reader.Len())
		if strings.Contains(h.Name, "/metadata.tar") {
			metadata = offset
		}
		if strings.Contains(h.Name, "/image.tar") {
			start, end = offset, offset+h.Size
			break
		}
	}
	var reads atomic.Int64
	var mode atomic.Int32
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Packages" {
			if mode.Load() == 5 {
				w.Write(mismatch)
				return
			}
			w.Write(index)
			return
		}
		var lo, hi int64
		if r.URL.Path != "/client-1.gpkg.tar" {
			t.Errorf("unexpected path %q", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &lo, &hi); err != nil || lo < end && hi >= start {
			t.Error("requested package image", r.Header)
			w.WriteHeader(400)
			return
		}
		reads.Add(hi - lo + 1)
		switch mode.Load() {
		case 1:
			w.WriteHeader(200)
			return
		case 2:
			w.Header().Set("Content-Range", "bytes 1-512/513")
			w.WriteHeader(206)
			return
		case 3:
			if lo == metadata {
				bad := bytes.Clone(data)
				bad[metadata] ^= 1
				http.ServeContent(w, r, "test", time.Time{}, bytes.NewReader(bad))
				return
			}
		case 4:
			http.Redirect(w, r, "/unexpected", http.StatusFound)
			return
		}
		http.ServeContent(w, r, "test", time.Time{}, bytes.NewReader(data))
	}))
	defer host.Close()
	transport, required, ring, cache := http.DefaultTransport, *binpkgRequireSignature, *binpkgTrustedKeyring, *binpkgDir
	defer func() {
		http.DefaultTransport, *binpkgRequireSignature, *binpkgTrustedKeyring, *binpkgDir = transport, required, ring, cache
	}()
	http.DefaultTransport = host.Client().Transport
	*binpkgRequireSignature, *binpkgTrustedKeyring, *binpkgDir = false, keyring, t.TempDir()
	run := func(ok bool, flags ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		args := append([]string{"--binhost", host.URL}, flags...)
		code := runBinaryAudit(t.Context(), append(args, "client"), &out, &stderr)
		if (code == 0) != ok || !ok && (out.Len() != 0 || stderr.Len() == 0) {
			t.Fatalf("code %d: %s %s", code, stderr.String(), out.String())
		}
		return out.String()
	}
	run(false, "--inspect")
	run(false, "--download-mbps", "NaN")
	run(false, "--download-mbps", "-1")
	*binpkgRequireSignature = true
	if plain := run(true); !strings.Contains(plain, "Index only") || reads.Load() != 0 {
		t.Fatalf("unexpected request %d %s", reads.Load(), plain)
	}
	var doc struct {
		Rows []struct{ Binaries []auditBinary }
	}
	if err := json.Unmarshal([]byte(run(true, "--json", "--inspect", "--download-mbps", "100")), &doc); err != nil {
		t.Fatal(err)
	}
	c := doc.Rows[0].Binaries[0]
	if c.Verification != "signed_metadata" || c.InspectedBytes != reads.Load() || c.InspectedBytes >= int64(len(data))/10 || c.Timing.Transfer == nil || !strings.Contains(c.Advice, "CFLAGS") {
		t.Fatalf("%+v", c)
	}
	text := run(true, "--inspect")
	for _, want := range []string{"CFLAGS (installed)", "-march=native", "-march=x86-64", "Verified signed metadata", "image unchecked"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q: %s", want, text)
		}
	}
	if err := os.WriteFile(*worldFile, []byte("cat/client\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	args := []string{"--binhost", host.URL, "--inspect", "--json", "client"}
	if code := runWorldAudit(t.Context(), args, &out, &stderr, time.Now()); code != 0 ||
		!strings.Contains(out.String(), "signed_metadata") || !strings.Contains(out.String(), "-march=x86-64") {
		t.Fatalf("world audit %d: %s %s", code, stderr.String(), out.String())
	}
	// An exact filter must not make a multi-slot package appear single-slot.
	other := filepath.Join(db, "cat/client-2")
	if err := os.Mkdir(other, 0755); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"SLOT": "2", "EAPI": "8", "repository": "gentoo", "CONTENTS": ""} {
		if err := os.WriteFile(filepath.Join(other, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(dir, "emerge.log")
	root := commandRootPath("/")
	now := time.Now().Unix()
	events := fmt.Sprintf("%d: >>> emerge (1 of 1) cat/client-2::gentoo to %s\n%d: ::: completed emerge (1 of 1) cat/client-2::gentoo to %s\n", now-100, root, now-10, root)
	if err := os.WriteFile(log, []byte(events), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	args = []string{"--binhost", host.URL, "--log", log, "cat/client-1"}
	if code := runBinaryAudit(t.Context(), args, &out, &stderr); code != 0 ||
		!strings.Contains(out.String(), "cat/client-1") || strings.Contains(out.String(), "Median merge") {
		t.Fatalf("slot filtering %d: %s %s", code, stderr.String(), out.String())
	}
	checkPlan := func(cached bool) {
		t.Helper()
		o := binaryAuditOptions{hosts: []string{host.URL}, inspect: true, local: true}
		sources, err := o.sources(t.Context(), nil, map[string]bool{"cat/client": true})
		if err != nil {
			t.Fatal(err)
		}
		p := vdb.Package{Category: "cat", Package: "client", Version: "1", Slot: "0", Repository: "gentoo", EAPI: "8"}
		var row planChoice
		settings := []auditSetting{{Name: "CFLAGS", Local: "-O2 -march=x86-64"}}
		d := mergeDurations{source: []float64{120}, binary: []float64{5}}
		err = row.choose(p, vdb.Package{}, settings, sources, "", mergehistory.Prediction{}, d, 100)
		if err != nil || !row.Switch || row.Candidate.Source != host.URL || row.Candidate.Cached != cached || (row.Candidate.Timing.Transfer == nil) != cached {
			t.Fatalf("plan cache=%t: %+v %v", cached, row, err)
		}
	}
	checkPlan(false)
	path := filepath.Join(*binpkgDir, "client-1.gpkg.tar")
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	before := reads.Load()
	checkPlan(true)
	doc.Rows = nil
	if err := json.Unmarshal([]byte(run(true, "--json", "--inspect", "--download-mbps", "100")), &doc); err != nil {
		t.Fatal(err)
	}
	c = doc.Rows[0].Binaries[0]
	if !c.Cached || c.Verification != "signed_archive" || c.InspectedBytes != 0 || c.Timing.Transfer != nil ||
		!strings.Contains(c.Preview, "--usepkgonly") || !strings.Contains(c.Preview, "--binpkg-dir") || !strings.Contains(c.Advice, "CFLAGS") {
		t.Fatalf("cached comparison: %+v", c)
	}
	if text := run(true); !strings.Contains(text, "No archive download needed") || reads.Load() != before {
		t.Fatalf("read %d extra bytes: %s", reads.Load()-before, text)
	}
	out.Reset()
	args = []string{"--binhost", host.URL, "--inspect", "--json", "client"}
	if code := runWorldAudit(t.Context(), args, &out, &stderr, time.Now()); code != 0 ||
		!strings.Contains(out.String(), "signed_archive") || reads.Load() != before {
		t.Fatalf("cached world audit %d: %s %s", code, stderr.String(), out.String())
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, m := range []int32{1, 2, 3, 4, 5} {
		mode.Store(m)
		run(false, "--inspect")
	}
	mode.Store(0)
	if err := os.WriteFile(keyring, testgpg.New(t, "other@example.invalid").Public, 0600); err != nil {
		t.Fatal(err)
	}
	run(false, "--inspect")
	if files, err := os.ReadDir(*binpkgDir); err != nil || len(files) != 0 {
		t.Fatal("inspection mutated cache", err)
	}
}
