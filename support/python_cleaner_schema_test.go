package support

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestPythonCleanerPublishedSchemaRequiresSafetyContract(t *testing.T) {
	data, err := os.ReadFile("../docs/schemas/python-cleaner-report-v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	required := map[string]bool{}
	for _, name := range schema.Required {
		required[name] = true
	}
	for _, name := range []string{"schema", "operation", "complete", "report", "plan"} {
		if !required[name] {
			t.Errorf("schema does not require %q", name)
		}
		if _, exists := schema.Properties[name]; !exists {
			t.Errorf("schema does not define %q", name)
		}
	}
}

func TestPythonCleanerV2DistinguishesInventoryFromResolution(t *testing.T) {
	data, err := os.ReadFile("../docs/schemas/python-cleaner-report-v2.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Required   []string
		Properties map[string]struct {
			Const      any
			Properties map[string]any
		}
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	if schema.Properties["schema"].Const != float64(2) || schema.Properties["resolution_checked"].Const != false {
		t.Fatal("wrong schema or resolution guarantee")
	}
	for _, name := range []string{"needs_work", "probe_requested", "resolution_checked", "complete"} {
		if !slices.Contains(schema.Required, name) {
			t.Errorf("missing %s", name)
		}
	}
	for _, name := range []string{"broken_interpreters", "inventory_issues"} {
		if schema.Properties["report"].Properties[name] == nil {
			t.Errorf("missing report.%s", name)
		}
	}
}
