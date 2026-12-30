package transactionlog

import (
	"bufio"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/atom"
)

type Package struct {
	UseID         string     `json:"use_id,omitempty"`
	CompilerID    string     `json:"compiler_id,omitempty"`
	MergeType     string     `json:"merge_type,omitempty"`
	Index         int        `json:"index"`
	Action        string     `json:"action"`
	CPV           string     `json:"cpv"`
	Started       time.Time  `json:"started"`
	Completed     *time.Time `json:"completed,omitempty"`
	CompileMillis *int64     `json:"compile_ms,omitempty"`
	Repository    string     `json:"repository,omitempty"`
}

type Transaction struct {
	ID        string     `json:"id"`
	Operation string     `json:"operation"`
	Status    string     `json:"status"`
	Started   time.Time  `json:"started"`
	Finished  *time.Time `json:"finished,omitempty"`
	Total     int        `json:"total"`
	Completed int        `json:"completed"`
	Packages  []Package  `json:"packages"`
	positions map[int]int
}

type Report struct {
	Schema       string         `json:"schema"`
	Matched      int            `json:"matched"`
	Malformed    int            `json:"malformed_lines"`
	Transactions []*Transaction `json:"transactions"`
	byID         map[string]*Transaction
}

// Read explicit logs oldest first. A missing default is normal before the
// first transaction. Never infer success from EOF or a count alone.
func Read(ctx context.Context, root, prefix string, paths []string) (Report, error) {
	r := Report{Schema: "arise.transactions.v1", Transactions: []*Transaction{}, byID: map[string]*Transaction{}}
	if len(paths) == 0 {
		tree, err := os.OpenRoot(root)
		if err != nil {
			return Report{}, err
		}
		defer tree.Close()
		name := filepath.Join(strings.TrimPrefix(prefix, "/"), Path)
		f, err := tree.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
		if os.IsNotExist(err) {
			return r, nil
		}
		if err != nil {
			return Report{}, err
		}
		if err = r.scan(ctx, f); err != nil {
			return Report{}, err
		}
	}
	for _, path := range paths {
		f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return Report{}, err
		}
		if err = r.scan(ctx, f); err != nil {
			return Report{}, err
		}
	}
	slices.SortStableFunc(r.Transactions, func(a, b *Transaction) int { return b.Started.Compare(a.Started) })
	r.Matched = len(r.Transactions)
	r.byID = nil
	return r, ctx.Err()
}

func (r *Report) scan(ctx context.Context, f *os.File) error {
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular transaction log", f.Name())
	}
	in := bufio.NewReader(f)
	discard := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := in.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			discard = true
			continue
		}
		if err == io.EOF && len(line) == 0 && !discard {
			return nil
		}
		if err != nil && err != io.EOF {
			return fmt.Errorf("read transaction log %s: %w", f.Name(), err)
		}
		if discard || err == io.EOF || !r.event(string(line[:len(line)-1])) {
			r.Malformed++
		}
		discard = false
		if err == io.EOF {
			return nil
		}
	}
}

func (r *Report) event(line string) bool {
	fields := map[string]string{}
	for field := range strings.SplitSeq(line, " ") {
		key, value, ok := strings.Cut(field, "=")
		if !ok || !token(key) || !token(value) || fields[key] != "" {
			return false
		}
		fields[key] = value
	}
	at, err := time.Parse(time.RFC3339Nano, fields["time"])
	id := fields["tx"]
	if err != nil || id == "" || fields["v"] != "1" {
		return false
	}
	tx := r.byID[id]
	if fields["event"] == "begin" {
		total, err := strconv.Atoi(fields["total"])
		if err != nil || total < 0 || fields["operation"] == "" || tx != nil {
			return false
		}
		tx = &Transaction{ID: id, Operation: fields["operation"], Total: total, Started: at, Status: "open", Packages: []Package{}, positions: map[int]int{}}
		r.Transactions = append(r.Transactions, tx)
		r.byID[id] = tx
		return true
	}
	if tx == nil || tx.Finished != nil {
		return false
	}
	if fields["event"] == "end" {
		status := fields["status"]
		if !validStatus(status) || status == "completed" && tx.Completed != tx.Total {
			return false
		}
		tx.Status, tx.Finished = status, &at
		tx.positions = nil
		return true
	}
	return tx.packageEvent(fields, at)
}

func (tx *Transaction) packageEvent(fields map[string]string, at time.Time) bool {
	i, err := strconv.Atoi(fields["index"])
	if err != nil || i < 1 || i > tx.Total || fields["action"] == "" {
		return false
	}
	cpv := fields["package"]
	pos, known := tx.positions[i]
	switch fields["event"] {
	case "start":
		if _, _, version, err := atom.SplitCPV(cpv); err != nil || version == "" || known {
			return false
		}
		tx.positions[i] = len(tx.Packages)
		tx.Packages = append(tx.Packages, Package{Index: i, CPV: cpv, Action: fields["action"], Started: at})
	case "complete":
		if !known {
			return false
		}
		p := &tx.Packages[pos]
		if p.CPV != cpv || p.Action != fields["action"] || p.Completed != nil {
			return false
		}
		kind := fields["merge_type"]
		if kind != "" && (kind != "binary" && kind != "source" || p.Action == "uninstall" || kind == "binary" && fields["compile_ms"] != "") {
			return false
		}
		if use, compiler := fields["use_id"], fields["compiler_id"]; use != "" || compiler != "" {
			_, uerr := hex.DecodeString(use)
			_, cerr := hex.DecodeString(compiler)
			if kind != "source" || fields["compile_ms"] == "" || len(use) != 32 || len(compiler) != 32 || uerr != nil || cerr != nil {
				return false
			}
			p.UseID, p.CompilerID = use, compiler
		}
		if value, ok := fields["compile_ms"]; ok {
			ms, err := strconv.ParseInt(value, 10, 64)
			if err != nil || ms < 0 || ms > int64((time.Duration(1<<63-1))/time.Millisecond) || p.Action == "uninstall" {
				return false
			}
			p.CompileMillis = &ms
		}
		p.Repository, p.MergeType = fields["repository"], kind
		p.Completed = &at
		tx.Completed++
	default:
		return false
	}
	return true
}
