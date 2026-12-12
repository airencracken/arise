package resumemaint

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/airencracken/gentooling"
)

type PortageTask struct {
	Type   string `json:"type"`
	Root   string `json:"root"`
	CPV    string `json:"cpv"`
	Action string `json:"action"`
}

type PortageQueues struct {
	Schema int           `json:"schema"`
	Active []PortageTask `json:"active"`
	Backup []PortageTask `json:"backup"`
}

// InspectPortage reads JSON only. Do not deserialize legacy Python objects,
// expose saved options or turn a foreign queue into executable actions.
func InspectPortage(tree *os.Root) (PortageQueues, error) {
	result := PortageQueues{1, []PortageTask{}, []PortageTask{}}
	f, err := tree.OpenFile("var/cache/edb/mtimedb", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	defer f.Close()
	const limit = 16 << 20
	info, err := f.Stat()
	if err != nil {
		return result, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return result, fmt.Errorf("expected a regular mtimedb of at most 16 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return result, err
	}
	var records map[string]json.RawMessage
	if len(data) > limit || json.Unmarshal(data, &records) != nil || records == nil {
		return result, fmt.Errorf("unreadable or legacy non-JSON mtimedb. Preserve it for inspection with a compatible Portage version")
	}
	for _, field := range []struct {
		name  string
		tasks *[]PortageTask
	}{{"resume", &result.Active}, {"resume_backup", &result.Backup}} {
		raw, ok := records[field.name]
		if !ok {
			continue
		}
		var queue struct {
			Merges [][]string `json:"mergelist"`
		}
		if json.Unmarshal(raw, &queue) != nil || queue.Merges == nil {
			return PortageQueues{}, fmt.Errorf("missing or malformed %s.mergelist", field.name)
		}
		for i, row := range queue.Merges {
			if !validPortageTask(row) {
				return PortageQueues{}, fmt.Errorf("unrecognized %s.mergelist entry %d", field.name, i+1)
			}
			*field.tasks = append(*field.tasks, PortageTask{row[0], row[1], row[2], row[3]})
		}
	}
	return result, nil
}

func validPortageTask(row []string) bool {
	if len(row) != 4 || !filepath.IsAbs(row[1]) || strings.ContainsAny(row[1], "\x00\r\n") {
		return false
	}
	if row[0] != "ebuild" && row[0] != "binary" && row[0] != "installed" {
		return false
	}
	if row[3] != "merge" && row[3] != "uninstall" {
		return false
	}
	_, err := gentooling.ParsePackageID(row[2])
	return err == nil
}
