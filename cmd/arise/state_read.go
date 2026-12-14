package main

import (
	"fmt"
	"io"
	"os"
	"runtime"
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
