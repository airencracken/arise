package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"syscall"
)

// Prefetch small files in bounded batches. Only the caller feeds the hash,
// always in the original sorted order. Large files still stream directly.
type stateEntry struct {
	info os.FileInfo
	data []byte
}

type stateBatch struct {
	paths   []string
	entries [48]stateEntry
	buf     [256 << 10]byte
	done    chan error
}

func (b *stateBatch) read() error {
	buf := b.buf[:]
	for i, path := range b.paths {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		b.entries[i] = stateEntry{info: info}
		if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() >= int64(len(buf)) {
			continue
		}
		// Read one byte past the expected end. Never hash a truncated
		// prefix if a file grows between stat and read.
		size := int(info.Size())
		file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		n, readErr := io.ReadFull(file, buf[:size+1])
		closeErr := file.Close()
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return fmt.Errorf("read %s: %w", path, readErr)
		}
		if closeErr != nil {
			return closeErr
		}
		if n != size {
			return fmt.Errorf("file size changed while fingerprinting %s", path)
		}
		b.entries[i].data = buf[:n:n]
		buf = buf[n:]
	}
	return nil
}

func visitStatePaths(paths []string, visit func(string, stateEntry) error) error {
	workers := min(6, runtime.GOMAXPROCS(0))
	if len(paths) < 512 || workers < 2 {
		for _, path := range paths {
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			if err := visit(path, stateEntry{info: info}); err != nil {
				return err
			}
		}
		return nil
	}

	// Each outstanding batch has its own buffered result, so the workers
	// can finish even if the writer fails before consuming all batches.
	window := make([]stateBatch, 2*workers)
	jobs := make(chan *stateBatch, len(window))
	var group sync.WaitGroup
	for range workers {
		group.Go(func() {
			for b := range jobs {
				b.done <- b.read()
			}
		})
	}
	defer func() { close(jobs); group.Wait() }()
	width := len(window[0].entries)
	for i, start := 0, 0; start < len(paths); i, start = i+1, start+width {
		b := &window[i%len(window)]
		if i >= len(window) {
			if err := b.visit(visit); err != nil {
				return err
			}
		} else {
			b.done = make(chan error, 1)
		}
		b.paths = paths[start:min(start+width, len(paths))]
		jobs <- b
	}
	count := (len(paths) + width - 1) / width
	for i := max(0, count-len(window)); i < count; i++ {
		if err := window[i%len(window)].visit(visit); err != nil {
			return err
		}
	}
	return nil
}

func (b *stateBatch) visit(fn func(string, stateEntry) error) error {
	if err := <-b.done; err != nil {
		return err
	}
	for i, path := range b.paths {
		if err := fn(path, b.entries[i]); err != nil {
			return err
		}
	}
	return nil
}

// Hide os.File's WriterTo method and reuse one buffer across the complete
// tree. io.Copy's generic file path otherwise allocates a fresh 32 KiB
// buffer for every VDB and policy file, creating gigabytes of short-lived
// garbage on large installed states.
type stateStream struct {
	buffer []byte
}

func (stream *stateStream) write(writer io.Writer, label, relative, current string, entry stateEntry) error {
	if err := writeStateHeader(writer, label, relative, entry.info.Mode()); err != nil {
		return err
	}
	return stream.writeContent(writer, current, entry)
}

func writeStateHeader(writer io.Writer, label, relative string, mode os.FileMode) error {
	_, err := io.WriteString(writer, label+"\x00"+filepath.ToSlash(relative)+"\x00"+strconv.FormatUint(uint64(mode), 10)+"\x00")
	return err
}

func (stream *stateStream) writeContent(writer io.Writer, current string, entry stateEntry) error {
	type readerOnly struct{ io.Reader }
	info := entry.info
	switch {
	case entry.data != nil:
		n, err := writer.Write(entry.data)
		if n != len(entry.data) && err == nil {
			return io.ErrShortWrite
		}
		return err
	case info.Mode().IsRegular():
		if stream.buffer == nil {
			stream.buffer = make([]byte, 128*1024)
		}
		file, err := os.OpenFile(current, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		n, copyErr := io.CopyBuffer(writer, readerOnly{file}, stream.buffer)
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		if n != info.Size() {
			return fmt.Errorf("file size changed while fingerprinting %s", current)
		}
		return closeErr
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(current)
		if err != nil {
			return err
		}
		_, err = io.WriteString(writer, target)
		return err
	default:
		return nil
	}
}

// Locked checks need independent entry digests, so workers can hash large
// files directly without waiting for a single ordered approval writer.
func digestStatePaths(root, label string, paths []string, entries map[string]string) error {
	type result struct {
		relative string
		sum      [sha256.Size]byte
	}
	results := make([]result, len(paths))
	workers := min(6, runtime.GOMAXPROCS(0), 1+len(paths)/512)
	errs := make([]error, workers)
	var group sync.WaitGroup
	for worker := range workers {
		group.Go(func() {
			var stream stateStream
			digest := sha256.New()
			for i := worker; i < len(paths); i += workers {
				path := paths[i]
				info, err := os.Lstat(path)
				if err != nil {
					errs[worker] = err
					return
				}
				relative, err := filepath.Rel(root, path)
				if err != nil {
					errs[worker] = err
					return
				}
				digest.Reset()
				if err := stream.write(digest, label, relative, path, stateEntry{info: info}); err != nil {
					errs[worker] = fmt.Errorf("fingerprint %s entry %s: %w", label, relative, err)
					return
				}
				results[i].relative = filepath.ToSlash(relative)
				digest.Sum(results[i].sum[:0])
			}
		})
	}
	group.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	for _, r := range results {
		entries[r.relative] = hex.EncodeToString(r.sum[:])
	}
	return nil
}
