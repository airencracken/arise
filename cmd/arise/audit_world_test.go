package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/vdb"
)

func TestAuditWorld(t *testing.T) {
	db := cleanupFixture(t)
	oldCache := *binpkgDir
	*binpkgDir = t.TempDir()
	t.Cleanup(func() { *binpkgDir = oldCache })
	root := commandRootPath("/")
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(*worldFile, "cat/client\ncat/base\ncat/new\n")
	write(filepath.Join(root, "app file"), "123456")
	if err := os.Link(filepath.Join(root, "app file"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	const suffix = " 00000000000000000000000000000000 123\n"
	write(filepath.Join(db, "cat/client-1/CONTENTS"), "obj /app file"+suffix+"obj /missing"+suffix)
	write(filepath.Join(db, "cat/old-1/CONTENTS"), "obj /link"+suffix)
	log := filepath.Join(root, "emerge.log")
	write(log, strings.ReplaceAll(`1700000000: >>> emerge (1 of 1) cat/old-1::gentoo to ROOT
1700000040: ::: completed emerge (1 of 1) cat/old-1::gentoo to ROOT
1700000050: >>> emerge (1 of 1) cat/client-1::gentoo to ROOT
1700000060: ::: completed emerge (1 of 1) cat/client-1::gentoo to ROOT
1700000100: >>> emerge (1 of 1) cat/new-1::gentoo to ROOT
1700000350: ::: completed emerge (1 of 1) cat/new-1::gentoo to ROOT
1700000351: >>> emerge (1 of 1) cat/client-1::gentoo to /
1700000750: ::: completed emerge (1 of 1) cat/client-1::gentoo to /
1700000751: >>> emerge (1 of 1) cat/client-1::gentoo to ROOT
`, "ROOT", root))
	old := *emergeLog
	t.Cleanup(func() { *emergeLog = old })
	*emergeLog = filepath.Join(root, "missing-log")
	run := func(want int, args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		code := runWorldAudit(t.Context(), args, &out, &stderr, time.Unix(1700000800, 0))
		if code != want || want != 0 && (stderr.Len() == 0 || out.Len() != 0) {
			t.Fatalf("%v: got %d: %s %s", args, code, out.String(), stderr.String())
		}
		return out.String()
	}
	read := func(args ...string) worldAuditReport {
		t.Helper()
		var r worldAuditReport
		raw := run(0, append([]string{"--json", "--log", log}, args...)...)
		if err := json.Unmarshal([]byte(raw), &r); err != nil || r.Schema != "arise.audit-world.v1" {
			t.Fatalf("%s: %v", raw, err)
		}
		return r
	}
	r := read("--limit", "1")
	if one := read("--sort", "rebuild", "client").Rows[0]; one.Rebuild.Packages != 2 || one.Rebuild.Seconds != 50 || one.Rebuild.Dependencies != 40 {
		t.Fatal(one)
	}
	if r.Matched != 2 || len(r.Rows) != 1 || r.Rows[0].CPV != "cat/new-2" || r.Rows[0].Seconds != 250 {
		t.Fatalf("%+v", r)
	}
	for _, order := range []string{"indirect", "deps", "size"} {
		r := read("--sort", order, "--limit", "0", "--log", log)
		if len(r.Rows) != 2 || r.Sort != order {
			t.Fatalf("%+v", r)
		}
		row := r.Rows[0]
		if row.CPV != "cat/client-1" || row.Seconds != 50 || row.DepSeconds != 40 || row.Timed != 2 || row.Bytes != 6 || row.Skipped != 1 || len(row.Deps) != 1 || row.Deps[0] != "cat/old-1" {
			t.Fatalf("%+v", row)
		}
	}
	if r := read("--exclude", "new,unused", "cat/*"); len(r.Rows) != 1 || r.Rows[0].CPV != "cat/client-1" {
		t.Fatal(r)
	}
	if r := read("--since", "13m", "client"); len(r.Rows) != 1 || r.Rows[0].Seconds != 50 {
		t.Fatal(r)
	}
	if r := read("--since", "10m", "client"); r.Sort != "deps" || len(r.Warnings) == 0 || r.Rows[0].Timed != 0 {
		t.Fatal(r)
	}
	if r := read("unmatched"); r.Matched != 0 || r.Rows == nil {
		t.Fatal(r)
	}
	out := run(0, "--verbose", "client")
	for _, want := range []string{"Merge history unavailable", "cat/client-1", "cat/old-1", "Partial size"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %s", want, out)
		}
	}
	run(1, "--log", *emergeLog)
	tx := filepath.Join(root, "tx")
	data := ""
	for i, ms := range []int{900000, 1100000, 9900000} {
		prefix := fmt.Sprintf("v=1 time=2023-11-14T22:15:00Z tx=run%d event=", i)
		data += prefix + "begin operation=update total=1\n" + prefix + "start index=1 action=install package=cat/old-1\n" + prefix + fmt.Sprintf("complete index=1 action=install package=cat/old-1 compile_ms=%d repository=gentoo\n", ms)
	}
	write(tx, data)
	r = read("--sort", "compile", "--transaction-log", tx)
	if r.Sort != "compile" || r.Rows[0].CPV != "cat/client-1" || r.Rows[0].Compile.Seconds != 1100 || r.Rows[0].Compile.Dependencies != 1100 || r.Rows[0].Seconds != 50 {
		t.Fatal(r)
	}
	r = read("--sort", "review", "--transaction-log", tx)
	if r.Matched != 2 || len(r.Rows[0].Review) != 1 || len(r.Rows[1].Review) != 1 {
		t.Fatal(r)
	}
	out = run(0, "--sort", "review", "--transaction-log", tx, "client")
	if !strings.Contains(out, "at least 15 min compiling") || !strings.Contains(out, "arise simulate --remove =cat/client-1") || !strings.Contains(out, "arise audit binary cat/old-1") {
		t.Fatal(out)
	}
	r = read("--sort", "review", "--transaction-log", tx, "--binaries", "client")
	if len(r.Rows) != 1 || len(r.Rows[0].Binaries) != 2 || r.Rows[0].Binaries[1].Installed != "cat/old-1" {
		t.Fatal(r)
	}
	if r := read("--sort", "compile", "--transaction-log", tx, "--since", "1m"); r.Sort != "deps" || r.Rows[0].Compile.Packages != 0 {
		t.Fatal(r)
	}
	run(1, "--transaction-log", *emergeLog)
	for _, args := range [][]string{{"--fix"}, {"--limit", "-1"}, {"--exclude", "["}, {"--sort", "bad"}, {"--since", "bad"}, {"client", "--fix"}} {
		run(2, args...)
	}
	write(filepath.Join(filepath.Dir(*worldFile), "world_sets"), "@unresolved\n")
	run(1)
}

func TestAuditWorldReviewThresholds(t *testing.T) {
	r := worldAuditReport{Sort: "review", Rows: []worldAuditRow{
		{CPV: "cat/big-1", Bytes: 1 << 30, Compile: worldEstimate{Seconds: 900, Packages: 1}, Rebuild: worldEstimate{Seconds: 3600, Packages: 1}},
		{CPV: "cat/slow-1", Direct: 1, Rebuild: worldEstimate{Seconds: 900, Packages: 1}},
		{CPV: "cat/shared-1", Direct: 1, Bytes: 1<<30 - 1, Rebuild: worldEstimate{Seconds: 899.5, Packages: 1}},
	}}
	if err := r.rank(t.Context(), 0, nil); err != nil || r.Matched != 2 || r.Rows[0].CPV != "cat/big-1" || len(r.Rows[0].Review) != 3 || r.Rows[1].CPV != "cat/slow-1" {
		t.Fatal(r, err)
	}
}

func TestAuditWorldSlotHistory(t *testing.T) {
	t.Setenv("ROOT", "/")
	pkgs := map[string]vdb.Package{}
	var log strings.Builder
	for i := 1; i <= 3; i++ {
		p := vdb.Package{Category: "cat", Package: "pkg", Version: fmt.Sprint(i), Repository: "gentoo", Slot: fmt.Sprint(i)}
		if i > 1 {
			pkgs[p.CPV()] = p
		}
		fmt.Fprintf(&log, "%d: >>> emerge (1 of 1) %s::gentoo to /\n%d: ::: completed emerge (1 of 1) %s::gentoo to /\n", 100*i, p.CPV(), 100*i+i, p.CPV())
	}
	file := filepath.Join(t.TempDir(), "history")
	if err := os.WriteFile(file, []byte(log.String()), 0600); err != nil {
		t.Fatal(err)
	}
	r := worldAuditReport{}
	times, err := r.readTimes(t.Context(), worldAuditOptions{logs: historyPaths{file}, now: time.Unix(500, 0)}, pkgs)
	if err != nil || len(times) != 2 || times["cat/pkg-2"].total != 2 || times["cat/pkg-3"].total != 3 {
		t.Fatalf("%v %v", times, err)
	}
}
