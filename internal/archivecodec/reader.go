// Package archivecodec shares compressed stream handling between repository
// snapshots and binary packages. Callers enforce their own member policies.
package archivecodec

import (
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os/exec"

	"github.com/klauspost/compress/zstd"
)

func Detect(header []byte) string {
	for _, signature := range []struct{ magic, codec string }{
		{"BZh", "bzip2"}, {"\x1f\x8b", "gzip"}, {"\xfd7zXZ\x00", "xz"},
		{"\x28\xb5\x2f\xfd", "zstd"}, {"\x04\x22\x4d\x18", "lz4"},
		{"\x02\x21\x4c\x18", "lz4"}, {"LZIP", "lzip"}, {"\x89LZO\x00\r\n\x1a\n", "lzop"},
	} {
		if bytes.HasPrefix(header, []byte(signature.magic)) {
			return signature.codec
		}
	}
	return ""
}

func Open(ctx context.Context, source io.Reader, codec string, maxMemory uint64) (io.Reader, func() error, error) {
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
		reader, err := zstd.NewReader(source, zstd.WithDecoderMaxMemory(maxMemory))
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
		if codec == "xz" {
			arguments = append(arguments, fmt.Sprintf("--memlimit-decompress=%d", maxMemory))
		}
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
		return nil, nil, fmt.Errorf("unsupported archive compression %q", codec)
	}
}

// Tar EOF can precede a codec checksum, a truncated trailer, or an external
// decoder failure. Accept bounded zero padding and finish the stream before
// treating extraction as successful. Abort promptly on any extraction error.
func FinishTar(reader io.Reader, closeReader func() error, archiveErr error) error {
	if archiveErr == nil {
		archiveErr = CheckPadding(reader)
	}
	closeErr := closeReader()
	if archiveErr != nil {
		return archiveErr
	}
	return closeErr
}

func CheckPadding(reader io.Reader) error {
	const maxPadding = 1 << 20
	var buf [8192]byte
	for total := 0; total <= maxPadding; {
		n, err := reader.Read(buf[:])
		total += n
		if total > maxPadding || len(bytes.Trim(buf[:n], "\x00")) != 0 {
			return fmt.Errorf("invalid trailing data after tar archive")
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("finish compressed archive: %w", err)
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	return nil
}
