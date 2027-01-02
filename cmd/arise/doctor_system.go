package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/airencracken/gentooling/readiness"
)

var systemAreas = []string{"network", "graphics", "session"}

func systemReport(area string) (readiness.Report, error) {
	if targetPrefix() != "" {
		return readiness.Report{}, fmt.Errorf("these OS checks require an unprefixed ROOT. For Prefix use doctor rescue")
	}
	p := commandRootPath("/")
	if !filepath.IsAbs(p) {
		return readiness.Report{}, fmt.Errorf("use an absolute ROOT")
	}
	root, err := os.OpenRoot(p)
	if err != nil {
		return readiness.Report{}, err
	}
	defer root.Close()
	return readiness.Diagnose(root, area)
}

func writeSystemReport(out io.Writer, area string, machine bool) error {
	r, err := systemReport(area)
	if err != nil {
		return err
	}
	if machine {
		return json.NewEncoder(out).Encode(r)
	}
	_, err = io.WriteString(out, r.Text())
	return err
}

func systemArea(name string) bool { return slices.Contains(systemAreas, name) }
