package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPMSCleanerEAPI(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, cpv := range []string{"cat/demo-1", "flat-1"} {
				root := t.TempDir()
				dir := filepath.Join(root, cpv)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				for k, v := range map[string]string{"EAPI": "0" + api + "\n", "CONTENTS": "obj /usr/lib/python2.7/x abc 0\nobj /usr/lib/perl5/5.12/x abc 0\n"} {
					if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0644); err != nil {
						t.Fatal(err)
					}
				}
				for _, audit := range []func(string) ([]VdbAuditResult, error){AuditPython, AuditPerl} {
					if rows, err := audit(root); len(rows) != 0 || err == nil || !strings.Contains(err.Error(), "unsupported EAPI") {
						t.Errorf("%s: %v %v", cpv, rows, err)
					}
				}
			}
		})
	}
}
