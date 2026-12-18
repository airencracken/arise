package ingest

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"sync"

	"github.com/airencracken/arise/internal/metadata"
)

// Each index value is a standalone gob stream. Encoding the same empty
// record twice gives us the local type definitions (only sent once) and
// a sample value message. Never assume persisted type IDs or field order.
var metadataHeader = sync.OnceValues(func() ([]byte, []byte) {
	var b bytes.Buffer
	enc := gob.NewEncoder(&b)
	var empty metadata.PackageMetadata
	if enc.Encode(&empty) != nil {
		return nil, nil
	}
	n := b.Len()
	if enc.Encode(&empty) != nil {
		return nil, nil
	}
	first, second := b.Bytes()[:n], b.Bytes()[n:]
	// A zero struct contains just the length, type ID and terminator.
	if len(second) < 3 || int(second[0]) != len(second)-1 || second[len(second)-1] != 0 || !bytes.HasSuffix(first, second) {
		return nil, nil
	}
	return first[:n-len(second)], second[1 : len(second)-1]
})

type scanDecoder struct {
	input   bytes.Reader
	decoder *gob.Decoder
}

func (s *scanDecoder) decode(raw []byte) (*metadata.PackageMetadata, error) {
	header, id := metadataHeader()
	if len(header) == 0 || !bytes.HasPrefix(raw, header) {
		return decodeValue(raw)
	}
	// A gob message starts with an unsigned byte count. A high first
	// byte encodes the negated width of a multi-byte count. Only feed a
	// value of the expected type, never a new definition, to this stream.
	body := raw[len(header):]
	if len(body) == 0 {
		return decodeValue(raw)
	}
	start := 1
	if body[0] >= 128 {
		start += 256 - int(body[0])
	}
	if start > len(body) || !bytes.HasPrefix(body[start:], id) {
		return decodeValue(raw)
	}
	if s.decoder == nil {
		s.input.Reset(raw)
		s.decoder = gob.NewDecoder(&s.input)
	} else {
		s.input.Reset(body)
	}
	var m metadata.PackageMetadata
	err := s.decoder.Decode(&m)
	s.input.Reset(nil)
	if err != nil {
		s.decoder = nil
		return nil, fmt.Errorf("decode: %w", err)
	}
	return &m, nil
}
