// Package jobserver shares compiler slots among simultaneous src_compile
// phases. Each cooperating build has one implicit job and a private FIFO
// for extra jobs. A departing worker cannot strand another worker's tokens.
package jobserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// Limit the initial byte count to less than one Linux pipe page.
const MaxJobs = 4096

type Pool struct {
	mu      sync.Mutex
	limit   int
	clients []*Lease
	failure error
}

type Lease struct {
	pool              *Pool
	path              string
	fd                int
	file              *os.File
	reclaiming        bool
	cap, held, target int
	ready             chan struct{}
}

func New(limit int) (*Pool, error) {
	if limit < 1 || limit > MaxJobs {
		return nil, fmt.Errorf("compiler jobs must be between 1 and %d", MaxJobs)
	}
	return &Pool{limit: limit}, nil
}

func (l *Lease) Path() string { return l.path }

// Cap the phase by the last configured jobs option. Preserve serial
// package.env overrides. The shell removes the same options only for emake.
func makeLimit(opts string, limit int) int {
	tokens := strings.Fields(opts)
	jobs := limit
	for i := 0; i < len(tokens); i++ {
		arg := tokens[i]
		var n string
		switch {
		case arg == "--":
			return jobs
		case arg == "-j" || arg == "--jobs":
			jobs = limit
			if i+1 < len(tokens) && digits(tokens[i+1]) {
				i++
				n = tokens[i]
			}
		case strings.HasPrefix(arg, "-j"):
			n = arg[2:]
		case strings.HasPrefix(arg, "--jobs="):
			n = arg[7:]
		}
		if v, err := strconv.Atoi(n); err == nil && v > 0 {
			jobs = min(v, limit)
		}
	}
	return jobs
}

func digits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// A fresh owner-only directory keeps the FIFO out of the ebuild's image,
// saved environment and package-controlled source tree.
func create(base string, drop bool) (string, int, error) {
	if !filepath.IsAbs(base) || strings.ContainsAny(base, " \t\r\n:\\$#") {
		return "", -1, fmt.Errorf("compiler jobserver needs an absolute work directory without MAKEFLAGS special characters")
	}
	dir, err := os.MkdirTemp(base, ".arise-jobs-")
	if err != nil {
		return "", -1, err
	}
	path := filepath.Join(dir, "slots")
	fail := func(e error) (string, int, error) {
		_ = os.Remove(path)
		_ = os.Remove(dir)
		return "", -1, e
	}
	if err := unix.Mkfifo(path, 0600); err != nil {
		return fail(err)
	}
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return fail(err)
	}
	if drop {
		if err := allowPortage(dir, path); err != nil {
			_ = unix.Close(fd)
			return fail(err)
		}
	}
	return path, fd, nil
}

func allowPortage(dir, path string) error {
	acct, err := user.Lookup("portage")
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(acct.Gid)
	if err != nil {
		return err
	}
	for _, name := range []string{dir, path} {
		if err := os.Chown(name, -1, gid); err != nil {
			return err
		}
	}
	if err := os.Chmod(path, 0660); err != nil {
		return err
	}
	return os.Chmod(dir, 0710)
}

func (p *Pool) Acquire(ctx context.Context, base, opts string, drop bool) (*Lease, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, fd, err := create(base, drop)
	if err != nil {
		return nil, err
	}
	l := &Lease{pool: p, path: path, fd: fd, file: os.NewFile(uintptr(fd), path), cap: makeLimit(opts, p.limit), ready: make(chan struct{})}
	p.mu.Lock()
	p.clients = append(p.clients, l)
	p.balance()
	p.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, errors.Join(ctx.Err(), l.Close())
	case <-l.ready:
		p.mu.Lock()
		err = p.failure
		p.mu.Unlock()
		if err != nil {
			return nil, errors.Join(err, l.Close())
		}
		return l, nil
	}
}

func (l *Lease) Close() error {
	p := l.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	i := slices.Index(p.clients, l)
	if i < 0 {
		return nil
	}
	p.clients = slices.Delete(p.clients, i, i+1)
	p.balance()
	return errors.Join(p.failure, l.file.Close(), os.Remove(l.path), os.Remove(filepath.Dir(l.path)))
}

func (p *Pool) balance() {
	if p.failure != nil {
		p.notify()
		return
	}
	// Round robin up to each configured ceiling. Older clients keep the
	// remainder when there are fewer slots than waiting phases.
	for _, l := range p.clients {
		l.target = 0
	}
	left := p.limit
	for left > 0 {
		before := left
		for _, l := range p.clients {
			if left > 0 && l.target < l.cap {
				l.target++
				left--
			}
		}
		if before == left {
			break
		}
	}
	p.failure = p.transfer()
	p.notify()
}

func (p *Pool) notify() {
	for _, l := range p.clients {
		if l.held > 0 || p.failure != nil {
			select {
			case <-l.ready:
			default:
				close(l.ready)
			}
		}
	}
}

// Read only surplus tokens as recipes finish. A phase can leave while a
// read is pending. Closing its pollable FIFO releases that reader.
func (l *Lease) reclaim(count int) {
	buf := make([]byte, count)
	n, err := l.file.Read(buf)
	p := l.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slices.Contains(p.clients, l) {
		return
	}
	l.reclaiming = false
	if err != nil {
		p.failure = err
	}
	l.held -= n
	p.balance()
}

func (p *Pool) transfer() error {
	free := p.limit
	var buf [MaxJobs]byte
	for _, l := range p.clients {
		if excess := l.held - l.target; excess > 0 && !l.reclaiming {
			l.reclaiming = true
			go l.reclaim(excess)
		}
		free -= l.held
	}
	for i := range buf {
		buf[i] = '+'
	}
	for _, l := range p.clients {
		grant := min(free, l.target-l.held)
		if grant <= 0 {
			continue
		}
		if l.held == 0 {
			l.held++
			free--
			grant--
		}
		if grant > 0 {
			n, err := unix.Write(l.fd, buf[:grant])
			if err != nil {
				return err
			}
			if n != grant {
				return fmt.Errorf("incomplete compiler jobserver grant")
			}
			l.held += n
			free -= n
		}
	}
	return nil
}
