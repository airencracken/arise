package planadapter

import (
	"strings"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/vdb"
)

// StateFromVDB converts independently scanned installed records into the
// validator's state model without implying repository metadata authority.
func StateFromVDB(packages []vdb.Package) planvalidate.State {
	state := InstalledState(packages)
	for _, pkg := range state {
		for class, expression := range pkg.Dependencies {
			if strings.TrimSpace(expression) == "" {
				delete(pkg.Dependencies, class)
			}
		}
	}
	return planvalidate.State{Packages: state}
}
