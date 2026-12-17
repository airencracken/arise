// Package tabletest connects Go test assertions to selected PMS data cells.
// Only test files should import it.
package tabletest

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/airencracken/gentooling/pmscheck"
)

// Keep the specification with the test binary. The offline guests run
// from a disposable root without a source tree or host file access.
//
//go:embed pms-cells.tsv
var cells string

var load = sync.OnceValues(func() (pmscheck.TableValues, error) {
	return pmscheck.ReadTableValues(strings.NewReader(cells))
})

func Yes(b bool) string {
	if b {
		return "Yes"
	}
	return "No"
}

// Feature is for a unique column on a panel with an EAPI selector.
func Feature(t *testing.T, api, column, value string) {
	t.Helper()
	values, err := load()
	if err != nil {
		t.Fatal(err)
	}
	var table string
	for key := range values {
		if key.EAPI == api && key.Row == "EAPI" && key.Column == column {
			if table != "" {
				t.Fatalf("ambiguous PMS header %q", column)
			}
			table = key.Table
		}
	}
	Observe(t, api, table, "EAPI", column, value, "observed")
}

// Observe records a successful, specific assertion. The audit also requires
// a unique passing event for the enclosing package and test.
func Observe(t *testing.T, api, table, row, column, value, kind string) {
	t.Helper()
	if t.Failed() {
		return
	}
	values, err := load()
	if err != nil {
		t.Fatal(err)
	}
	o := pmscheck.Observation{Cell: pmscheck.Cell{EAPI: api, Table: table, Row: row, Column: column}, Value: value, Kind: kind}
	if err := values.Check(o); err != nil {
		t.Error(err)
		return
	}
	data, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("PMS_TABLE %s", data)
}

// Chapter 9 added the initial-directory table in edition 8.
func Format(t *testing.T, api string, number int, format string) {
	t.Helper()
	if api == "7" {
		number--
	}
	Observe(t, api, fmt.Sprintf("9.%d", number), "EAPI", "Format", format, "observed")
}
