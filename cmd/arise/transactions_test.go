package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/transactionlog"
)

func TestTransactionPackageTiming(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ROOT", root)
	t.Setenv("EPREFIX", "")
	log := beginHistory("install", 3)
	for i, name := range []string{"cat/src-1", "cat/bin-1", "cat/legacy-1"} {
		log.Package(i+1, "install", name, false)
		log.CompleteMerge(i+1, "install", name, []string{"source", "binary", ""}[i], "gentoo")
	}
	finishHistory(log, nil)
	var out bytes.Buffer
	if err := writeTransactions(t.Context(), &out, nil, nil, time.Time{}, time.Time{}, time.UTC, 0, false, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"cat/src-1  (source, ", "cat/bin-1  (binary, ", "cat/legacy-1\n"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
}

func TestTransactionHistoryCLI(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ROOT", root)
	t.Setenv("EPREFIX", "")
	start := beginInstallHistory(resolve.ResolveConfig{BuildPkgOnly: true}, 1)
	if start != nil {
		t.Fatal("build-only execution recorded as a merge")
	}
	read := func(code int, args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if got := runHistoryWithWriters(t.Context(), append([]string{"transactions"}, args...), &out, &stderr, time.Now()); got != code {
			t.Fatalf("exit %d: %s", got, stderr.String())
		}
		return out.String()
	}
	if text := read(0); !strings.Contains(text, "No matching") {
		t.Fatal(text)
	}
	if _, err := os.Stat(filepath.Join(root, transactionlog.Path)); !os.IsNotExist(err) {
		t.Fatal("history created a log")
	}
	l := beginInstallHistory(resolve.ResolveConfig{Update: true}, 2)
	l.Package(1, "update", "cat/pkg-2", false)
	l.RecordCompile(1, "gentoo", 90*time.Second)
	l.Package(1, "update", "cat/pkg-2", true)
	l.Package(2, "install", "cat/next-1", false)
	l.RecordCompile(2, "gentoo", 10*time.Minute)
	finishHistory(l, context.Canceled)
	l = beginInstallHistory(resolve.ResolveConfig{Resume: true}, 1)
	l.Package(1, "install", "cat/next-1", false)
	l.Package(1, "install", "cat/next-1", true)
	finishHistory(l, errors.New("do not log this"))
	text := read(0, "--since", "1d", "pkg")
	prev := *verbose
	*verbose = true
	detailed := read(0, "pkg")
	*verbose = prev
	if !strings.Contains(detailed, "src_compile 1m30s") || strings.Contains(detailed, "10m0s") {
		t.Fatal(detailed)
	}
	for _, want := range []string{"update", "interrupted", "1 of 2", "cat/next-1", "completion not recorded", "arise doctor health"} {
		if !strings.Contains(text, want) {
			t.Fatal(text)
		}
	}
	data := read(0, "--json", "--limit", "1", "cat/n*")
	var r transactionlog.Report
	if err := json.Unmarshal([]byte(data), &r); err != nil || r.Schema != "arise.transactions.v1" || r.Matched != 2 || len(r.Transactions) != 1 || r.Transactions[0].Operation != "resume" || r.Transactions[0].Status != "failed" || strings.Contains(data, "do not log") {
		t.Fatal(data, err)
	}
	read(2, "--format", "compact")
	read(2, "--kind", "merge")
	read(1, "--log", filepath.Join(root, "missing"))
	l = beginInstallHistory(resolve.ResolveConfig{}, 4)
	for i, cpv := range []string{"cat/a-1", "cat/b-1", "cat/c-1", "cat/search-result-1"} {
		l.Package(i+1, "install", cpv, false)
		l.Package(i+1, "install", cpv, true)
	}
	finishHistory(l, nil)
	if got := read(0, "search-result"); !strings.Contains(got, "cat/search-result-1") {
		t.Fatal(got)
	}
}
