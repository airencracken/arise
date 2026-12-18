package ingest

import (
	"bytes"
	"encoding/gob"
	"reflect"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
)

func encodeScanRecord(t testing.TB, record any) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := gob.NewEncoder(&b).Encode(record); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestScanDecoderIndependentRecords(t *testing.T) {
	full := encodeScanRecord(t, &metadata.PackageMetadata{Category: "cat", Package: "first", Maintainers: []string{"a", "b"}, Unknown: map[string]string{"K": "V"}, DESCRIPTION: strings.Repeat("abc", 30000)})
	small := encodeScanRecord(t, &metadata.PackageMetadata{Package: "next"})
	legacy := encodeScanRecord(t, &struct{ Package string }{"older"})
	header, _ := metadataHeader()
	var scan scanDecoder
	for _, raw := range [][]byte{full, small, legacy, full, nil, small, full[:len(full)-1], small, header, append(bytes.Clone(header), 128), small, full} {
		got, err := scan.decode(raw)
		want, referenceErr := decodeValue(raw)
		if (err == nil) != (referenceErr == nil) || !reflect.DeepEqual(got, want) {
			t.Fatalf("standalone and batch decode disagree at length %d: %v vs %v", len(raw), err, referenceErr)
		}
	}
}

func BenchmarkScanDecoder(b *testing.B) {
	raw := encodeScanRecord(b, &metadata.PackageMetadata{Category: "cat", Package: "test", Version: "1", EAPI: "8", RDEPEND: "cat/lib", Maintainers: []string{"one"}})
	for _, mode := range []string{"standalone", "scan"} {
		b.Run(mode, func(b *testing.B) {
			var scan scanDecoder
			decode := decodeValue
			if mode == "scan" {
				decode = scan.decode
			}
			b.ReportAllocs()
			for b.Loop() {
				m, err := decode(raw)
				if err != nil || m.RDEPEND != "cat/lib" {
					b.Fatal(err)
				}
			}
		})
	}
}
