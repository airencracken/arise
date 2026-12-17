package fetch

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/distfiles"
)

func TestHTTPDistfileRepresentation(t *testing.T) {
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	if _, err := gz.Write([]byte("archive contents")); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Some archive servers label the actual .gz file as gzip encoded.
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(archive.Bytes())
	}))
	defer server.Close()
	dir := t.TempDir()
	a := testArtifact(archive.Bytes(), server.URL+"/source.tar.gz")
	a.Name = "source.tar.gz"
	if _, err := new(Fetcher).Acquire(t.Context(), []distfiles.Artifact{a}, FetchConfig{DistfilesDir: dir}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, a.Name)); err != nil || !bytes.Equal(b, archive.Bytes()) {
		t.Fatalf("archive changed: %v", err)
	}
}
