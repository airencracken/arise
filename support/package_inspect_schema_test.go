package support

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/packageinspect"
)

func TestPackageInspectSchemaContract(t *testing.T) {
	data, err := os.ReadFile("../docs/schemas/package-inspect-v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	if schema["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
		t.Fatalf("draft = %v", schema["$schema"])
	}
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("properties is not an object")
	}
	identity, ok := properties["schema"].(map[string]any)
	if !ok || identity["const"] != "arise.package-inspect.v1" {
		t.Fatalf("schema identity = %#v", properties["schema"])
	}
	required, ok := schema["required"].([]any)
	if !ok || len(required) != 8 {
		t.Fatalf("required fields = %#v", schema["required"])
	}
}

func TestCurrentPackageInspectionContract(t *testing.T) {
	data, err := os.ReadFile("../docs/schemas/package-inspect-v2.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties  map[string]struct{ Const string }
		Definitions map[string]struct{ Required []string } `json:"$defs"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	if got := schema.Properties["schema"].Const; got != packageinspect.Schema {
		t.Errorf("schema %q, command %q", got, packageinspect.Schema)
	}
	for _, key := range []string{"package", "complete", "requirements", "unresolved"} {
		if !slices.Contains(schema.Definitions["kernel_requirements"].Required, key) {
			t.Errorf("missing kernel requirement field %q", key)
		}
	}
	for _, path := range []string{"../arise.texi", "../arise.1"} {
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), packageinspect.Schema) {
			t.Errorf("%s does not document %s: %v", path, packageinspect.Schema, err)
		}
	}
}
