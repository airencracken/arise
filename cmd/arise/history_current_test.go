package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryCurrent(t *testing.T) {
	dir := t.TempDir()
	proc := filepath.Join(dir, "proc")
	log := filepath.Join(dir, "emerge.log")
	healthWrite(t, log, `100: >>> emerge (1 of 2) dev/clang-1::gentoo to /
200: ::: completed emerge (1 of 2) dev/clang-1::gentoo to /
210: >>> emerge (2 of 2) dev/clang-2::gentoo to /
410: ::: completed emerge (2 of 2) dev/clang-2::gentoo to /
420: >>> emerge (1 of 1) dev/clang-2::gentoo to /
820: ::: completed emerge (1 of 1) dev/clang-2::gentoo to /
830: >>> emerge (1 of 1) dev/other-1::gentoo to /
831: *** terminating.
840: >>> emerge (1 of 1) dev/old-1::gentoo to /
850: >>> emerge (143 of 226) dev/clang-2::gentoo to /
860: >>> emerge (144 of 226) dev/new-3::gentoo to /
870: >>> emerge (145 of 226) dev/slow-2::gentoo to /
`)
	if err := os.MkdirAll(filepath.Join(proc, "17/fd"), 0755); err != nil {
		t.Fatal(err)
	}
	for fd, path := range map[string]string{"1": "/var/log/portage/dev:clang-2:20260101-235904.log", "2": "/var/tmp/portage/dev/new-3/temp/build.log", "3": "/logs/build/dev/other-1:123.log", "4": "/logs/dev:old-1:123.log", "5": "/logs/dev:slow-2:123.log.active"} {
		if err := os.Symlink(path, filepath.Join(proc, "17/fd", fd)); err != nil {
			t.Fatal(err)
		}
		flags := "0100001"
		if fd == "4" {
			flags = "0100000"
		}
		healthWrite(t, filepath.Join(proc, "17/fdinfo", fd), "flags:\t"+flags+"\n")
	}
	run := func(now int64, args ...string) string {
		t.Helper()
		var out, diag bytes.Buffer
		code := runHistoryCurrent(t.Context(), append([]string{"--log", log}, args...), &out, &diag, time.Unix(now, 0), proc)
		if code != 0 {
			t.Fatal(code, diag.String())
		}
		return out.String()
	}
	text := run(900)
	for _, expected := range []string{"143 of 226", "50 seconds", "4 minutes and 10 seconds left", "2 merges for the same version", "3m 20s to 6m 40s", "dev/new-3", "No previous successful timing"} {
		if !strings.Contains(text, expected) {
			t.Fatal(expected, text)
		}
	}
	var r currentReport
	if err := json.Unmarshal([]byte(run(900, "--json")), &r); err != nil || len(r.Jobs) != 2 || r.Schema != "arise.history-current.v1" || r.Jobs[0].Prediction.Seconds != 300 || *r.Jobs[0].Remaining != 250 || r.Jobs[1].Remaining != nil {
		t.Fatal(r, err)
	}
	if text := run(1200, "clang"); !strings.Contains(text, "past the historical median") || strings.Contains(text, "dev/new") {
		t.Fatal(text)
	}
	if text := run(900, "old"); !strings.Contains(text, "No active merges confirmed") {
		t.Fatal(text)
	}
	if strings.Contains(text, "Mean") || strings.Contains(run(900, "--json"), `"details"`) {
		t.Fatal("details should be opt-in")
	}
	details := run(900, "--within", "150s", "clang")
	for _, want := range []string{"Mean     5m 00s", "Mode     No repeated duration", "1m 40s median absolute deviation", "1 of 2 finished within the next 2 minutes and 30 seconds", "4m 10s median", "5m 50s 90th percentile"} {
		if !strings.Contains(details, want) {
			t.Fatal(want, details)
		}
	}
	if text := run(1050, "--details", "clang"); !strings.Contains(text, "Only one merge lasted longer. It took another 3m 20s") {
		t.Fatal(text)
	}
	if text := run(1250, "--details", "clang"); !strings.Contains(text, "Time left is unknown") {
		t.Fatal(text)
	}
	raw := run(1050, "--json", "--within=1m")
	var report currentReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil || len(report.Jobs) != 2 || report.Jobs[1].Details != nil {
		t.Fatal(raw, err)
	}
	d := report.Jobs[0].Details
	if d == nil || d.LongerRuns != 1 || *d.MedianLeft != 200 || d.WithinSeconds != 60 || d.FinishedWithin == nil || *d.FinishedWithin != 0 || d.ModeSeconds != nil {
		t.Fatal(raw)
	}
}

func TestHistoryCurrentInvalidWindow(t *testing.T) {
	for _, v := range []string{"", "0s", "-1m", "0.5s", "15", "5000000000h"} {
		var out, diag bytes.Buffer
		if code := runHistoryCurrent(t.Context(), []string{"--within=" + v}, &out, &diag, time.Now(), ""); code != 2 || !strings.Contains(diag.String(), "positive duration") {
			t.Fatal(v, code, diag.String())
		}
	}
}

func TestHistoryCurrentRealWriter(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "emerge.log")
	healthWrite(t, log, "100: >>> emerge (1 of 1) cat/current-fixture-1 to /\n140: ::: completed emerge (1 of 1) cat/current-fixture-1 to /\n200: >>> emerge (1 of 1) cat/current-fixture-2 to /\n")
	file, err := os.Create(filepath.Join(dir, "cat:current-fixture-2:20261218.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	run := func(mode string) string {
		var out, diag bytes.Buffer
		if code := runHistoryWithWriters(t.Context(), []string{mode, "--log", log}, &out, &diag, time.Unix(215, 0)); code != 0 {
			t.Fatal(code, diag.String())
		}
		return out.String()
	}
	if out := run("-c"); !strings.Contains(out, "25 seconds left") || !strings.Contains(out, "same package") {
		t.Fatal(out)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if out := run("current"); !strings.Contains(out, "No active merges confirmed") {
		t.Fatal(out)
	}
}
