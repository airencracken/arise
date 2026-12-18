# Repository layout audit

Arise and Gentooling checked the 12 queued tree references in each of
[PMS 7](https://projects.gentoo.org/pms/7/pms.html),
[PMS 8](https://projects.gentoo.org/pms/8/pms.html), and
[PMS 9](https://projects.gentoo.org/pms/9/pms.html). The
[review queue](pms-review.tsv) gives each source line and required test.
These checks cover discovery and updates. Full compliance remains open.

## Reproduce the checks

From Arise, run the portable integration tests and verify the queue.

```sh
go test -count=1 ./internal/integration ./internal/moveinst ./internal/worldmaint \
  -run '^TestPMS(RecipeTree|MountedRepository|TreeReaders|TreeUpdates|VersionedSlotMoves|UpdateFiles|OrderedWorldMoves)$'
python3 -B scripts/pms_review.py TREE --require-closed
```

From a Gentooling checkout, export the
[shared fixtures](https://github.com/airencracken/gentooling/blob/f872bdae8075e763e820bea981c021ec7276d741/pmscheck/tree.go)
or use the [adapter protocol](https://github.com/airencracken/gentooling/blob/f872bdae8075e763e820bea981c021ec7276d741/cmd/pmscheck/README.md#repository-layout)
to test another reader. Each JSON line contains the EAPI, files, link
targets, PMS section, and expected result. The runner needs Go 1.24 or
newer and no Gentoo install.

```sh
go run ./cmd/pmscheck -op tree -export > tree.jsonl
go run ./cmd/pmscheck -cases tree.jsonl
```

## Expected behavior

- **Chapter 4 and sections 4.1–4.3.** The [source tests](../../internal/integration/recipe_tree_test.go)
  check 18 layouts per edition through indexing, search, and repair.
  Resolve a link before processing a following `..`. Ignore support
  directories, hidden entries, CVS, and misnamed ebuilds. A missing
  category, missing package, and package with no valid versions all
  produce an empty version list. An explicit empty category list
  excludes everything. Without a list Arise infers categories and
  excludes known repository support directories.
- **§4.4.** A master can supply a category. It cannot supply the
  repository EAPI. An absent top-level `eapi` means 0. An unsupported
  EAPI in either tree stops discovery. An unrecognized file, named
  pipe, or looping link under `profiles` must have no effect.
  The [refresh test](../../internal/integration/tree_readers_test.go)
  also changes an existing tree and checks the index, cache, and worker
  preflight after each change.
- **§4.4.4.** The [update tests](../../internal/moveinst/pms_test.go)
  use quarterly names for 0 and 7 and arbitrary non-hidden filenames
  for 8 and 9. A link to a regular update file works. Dangling links,
  directories, and pipes supply no commands. Apply lines in order.
  Across files Arise uses chronological quarters or byte order.
  The examples verify installed slots, ABI suffixes, dependencies,
  preserved world version constraints, and an empty second repair plan.

## Mounted targets

The [inspection tests](../../internal/integration/mounted_tree_test.go)
use a temporary mount directory and valid checksums even for files
outside it. A relative link to a sibling inside the target works.
A missing master or an escape through a category, source, cache, or
eclass prevents acceptance of the candidate. Detached inspection
also rejects absolute links because resolving them against the host
could select the wrong file. This is an Arise safety policy for the
tested repository reads. Native scans follow ordinary host links.

## Cross-checks

Run `make compare-tree` with Portage and pkgcore installed for Python
3.14. The [comparison table](DIFFERENCES.md#repository-versions)
shows where direct version listings differed. Run `make test-live-layout`
to compare the configured Portage trees. The audit run agreed on 37,636
versions and 650 update commands across six repositories.

The cache regressions originally admitted a version from an unsupported
tree and a CVS package, and reported hidden entries as errors. A dangling
update link stopped all moves. The fixed readers pass those tests.
Nine temporary changes to the shared reader each caused replay failures
in all three editions. They disabled link resolution, support directory
filtering, empty-list handling, CVS exclusion, file type checks, suffix
checks, master validation, the EAPI 0 fallback, or unknown EAPI rejection.
