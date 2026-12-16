# Where the tools disagree

Compare Arise, Portage and pkgcore on the same synthetic inputs. Each row
shows a reproducible difference. **Open** means the interpretation is still
under review. Agreement between two tools alone cannot settle a PMS question.

## Reproduce a result

Run the comparisons from the Arise checkout with Portage and pkgcore
installed for Python 3.14.

```sh
make compare-use-choices
make compare-version-operators
```

- **USE choices** declare `a b c d e`. Only the listed flags are enabled.
  Each example uses the fewest enabled flags that produced those three
  answers for the expression. See [nested choices](PMS.md#nested-choices)
  and the [fixture](../../internal/planadapter/use_choices_test.go).
- **Version matches** test an atom against one candidate. See
  [version comparison](PMS.md#check-names-and-versions) and the
  [fixture](../../internal/resolve/version_live_test.go).

These tests exercise expression evaluation and version matching.
For the wider context, see the [PMS audit](PMS.md) and the
[compatibility suites](../../COMPATIBILITY.md).

## Update the matrix

Run `python3 -B site/differences.py > /tmp/arise-differences.json` from
a clean checkout of the revision being compared. Review the changes against
[the saved snapshot](differences.json) before replacing it. The generator
retains review notes for identical inputs, outcomes and EAPIs. Investigate
disappearing differences and record the resolution in the
[review plan](PMS_REVIEW.md). When changing a row’s `status`, add a
`reason` with the relevant PMS section or regression test.
Run `python3 -B site/build.py` and `python3 -B site/test_site.py` to
check the result.
