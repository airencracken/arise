// Package transactionlog records optional package history. Recovery must
// always use the durable journal and checkpoint, never this event stream.
package transactionlog

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const Path = "var/log/arise/transactions.log"

type Log struct {
	mu      sync.Mutex
	file    *os.File
	id      string
	err     error
	compile map[int]string
}

// Open under ROOT so an absolute link in a mounted system cannot redirect
// writes to a host log. Keep each event in one append, including for -j.
func Begin(root, prefix, operation string, total int) (*Log, error) {
	if !token(operation) || total < 0 {
		return nil, errors.New("invalid transaction")
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	name := filepath.Join(strings.TrimPrefix(prefix, "/"), Path)
	if err := tree.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return nil, err
	}
	f, err := tree.OpenFile(name, os.O_CREATE|os.O_RDWR|os.O_APPEND|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err == nil && (!st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Sys().(*syscall.Stat_t).Nlink != 1) {
		err = fmt.Errorf("%s must be a private regular file with a single link", name)
	}
	if err == nil && st.Size() > 0 {
		// Isolate a torn tail without turning a partial end into a valid
		// completion. A later begin must still be readable.
		var last [1]byte
		if _, err = f.ReadAt(last[:], st.Size()-1); err == nil && last[0] != '\n' {
			_, err = f.WriteString(" incomplete\n")
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	l := &Log{file: f, id: rand.Text()}
	l.write("begin", fmt.Sprintf("operation=%s total=%d", operation, total))
	if l.err != nil {
		f.Close()
		return nil, l.err
	}
	return l, nil
}

// Use only plain logfmt tokens. Never include command lines, environment,
// repository URLs, raw error strings or untrusted output from ebuilds.
func token(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '!' || c > '~' || c == '=' || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}

func (l *Log) write(event, fields string) {
	if l.err == nil {
		_, l.err = fmt.Fprintf(l.file, "v=1 time=%s tx=%s event=%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), l.id, event, fields)
	}
}

// Hold the measurement until the corresponding package completes. Failed
// and interrupted installations must never contribute a timing sample.
func (l *Log) RecordCompile(index int, repository string, elapsed time.Duration) {
	if l == nil || elapsed < 0 || index < 1 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.compile == nil {
		l.compile = map[int]string{}
	}
	fields := fmt.Sprintf(" compile_ms=%d", elapsed.Milliseconds())
	if token(repository) {
		fields += " repository=" + repository
	}
	l.compile[index] = fields
}

// SettingsID permits comparison with current policy without persisting its contents.
func SettingsID(value string) string { return fmt.Sprintf("%.16x", sha256.Sum256([]byte(value))) }

// RecordSettings groups future source timings without writing raw build
// flags, paths, or environment variables into the transaction log.
func (l *Log) RecordSettings(index int, use, compiler string) {
	if l == nil || index < 1 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.compile[index] == "" || strings.Contains(l.compile[index], " use_id=") {
		return
	}
	l.compile[index] += " use_id=" + SettingsID(use) + " compiler_id=" + SettingsID(compiler)
}

func (l *Log) Package(index int, action, cpv string, done bool) {
	l.packageEvent(index, action, cpv, done, "", "")
}

// CompleteMerge records how the installed package was produced. A missing
// compile measurement alone cannot distinguish a binary from a source merge.
func (l *Log) CompleteMerge(index int, action, cpv, kind, repository string) {
	l.packageEvent(index, action, cpv, true, kind, repository)
}

func (l *Log) packageEvent(index int, action, cpv string, done bool, kind, repository string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if index < 1 || !token(action) || !token(cpv) {
		l.err = errors.New("invalid package event")
		return
	}
	event := "start"
	fields := fmt.Sprintf("index=%d action=%s package=%s", index, action, cpv)
	if done {
		event = "complete"
		fields += l.compile[index]
		if action != "uninstall" && (kind == "source" || kind == "binary") {
			fields += " merge_type=" + kind
			if token(repository) && !strings.Contains(l.compile[index], " repository=") {
				fields += " repository=" + repository
			}
		}
	}
	delete(l.compile, index)
	l.write(event, fields)
}

func (l *Log) Finish(status string) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validStatus(status) {
		l.err = errors.New("invalid transaction outcome")
	}
	l.write("end", "status="+status)
	return errors.Join(l.err, l.file.Close())
}

func validStatus(s string) bool {
	return s == "completed" || s == "failed" || s == "interrupted"
}
