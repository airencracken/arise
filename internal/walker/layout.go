package walker

import (
	"context"

	"github.com/airencracken/gentooling"
)

type sourceFile struct {
	path, category, pn, version string
}

// Both index scans and direct queries use Gentooling's PMS 4.1–4.3 rules.
// The lookup order includes the selected repository first, then its masters.
func walkSources(ctx context.Context, repo string, dirs []string, visit func(sourceFile) error) error {
	tree, err := (gentooling.RepositoryFiles{}).OpenRecipeTree(repo, dirs[1:]...)
	if err != nil {
		return err
	}
	return tree.Walk(ctx, func(recipe gentooling.Recipe) error {
		id := recipe.ID
		return visit(sourceFile{recipe.Path, id.Category, id.Name, id.Version})
	})
}
