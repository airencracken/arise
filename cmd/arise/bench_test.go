package main

import (
	"errors"
	"testing"
)

func TestBenchmarkReportsOperationFailure(t *testing.T) {
	calls := 0
	got := runBenchOp("probe", 3, func() error {
		calls++
		if calls == 2 {
			return errors.New("failed lookup")
		}
		return nil
	})
	if got.AriseCorrect || got.AriseOps != 0 {
		t.Fatalf("reported throughput for a failed operation: %+v", got)
	}
}

func TestQuickSearchBenchmarks(t *testing.T) {
	results := runBenchmarks(10, false, "search")
	if len(results) != 3 {
		t.Fatalf("expected all three search probes: %+v", results)
	}
	for _, result := range results {
		if !result.AriseCorrect {
			t.Errorf("search probe failed: %+v", result)
		}
	}
}
