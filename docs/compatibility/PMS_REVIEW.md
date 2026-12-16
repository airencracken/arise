# Finishing the PMS audit

Target EAPIs 7, 8 and 9. Keep the [release on hold](PMS.md#release-criteria).
The [queue](pms-review.tsv) preserves the 175 open references at Arise
`ed86349`. Repeated wording across editions counts several times. One
experiment can answer several questions.

[TREE](PMS_TREE.md) and [STACK](PMS_STACK.md) are checked for all three editions. The separate
[child substitution question](DIFFERENCES.md#profile-substitutions) remains open.

## First session

Run these from the repository root.

```sh
python3 -B scripts/pms_review.py
python3 -B scripts/pms_review.py EAPI --eapi 9
go test -count=1 ./internal/search ./internal/integration -run '^TestPMS(SearchExpansion|TreeReaders)$'
make compare-use-choices
make compare-version-operators
```

Start with **EAPI**. Give a disposable master and overlay one valid version
and one with an unknown header, a plausible cache record and a source
statement that would write a sentinel. Swap the headers, keep the cache,
then change the master EAPI. Compare cold indexing, refresh, direct lookup,
inspection, build preflight and repair selection. Check that the valid sibling
survives, the unsupported version supplies no trusted metadata and the
sentinel stays absent. As a control, verify the sentinel can fire in a
supported, deliberately evaluated fixture. Keep header-only diagnostics
separate from a decision to execute a recipe.

Then take **USE**. Reproduce the first example below and vary just the
extra parentheses. Keep the same flags and conditional. Record the
immediate children counted by each evaluator.

## Work order

Each row names a queue filter. The counts describe the starting inventory.
Finish one behavior across the applicable EAPIs before changing subjects.

| Work | References | Experiment and observable result |
| --- | ---: | --- |
| EAPI | 30 | Run the sentinel fixture. Trace comparisons through helper calls and external readers. Introduce a numeric ordering check and show the audit detects it. |
| USE | 15 | Compare nested and inactive alternatives. Follow a failed assertion through search, resolver, replay and binary install. Verify that no phase starts. |
| TREE | 36 | Repeat [tree changes](../../internal/integration/tree_readers_test.go) with a mounted root, a link before `..` and a missing master. Check ordered, version-limited slot moves against the resulting VDB and world. |
| PROFILE | 17 | Vary the owning repository, unsupported parents and stable keywords. Compare the system set and final forced, masked and default flags with algorithm 5.1. |
| STACK | 18 | Challenge [both profile readers](../../internal/portage/profile_stacking_test.go) with removal, reset, redeclaration and delayed expansion groups. Verify the value at substitution time. |
| ENV | 17 | Capture the shell and child process environment at phase entry. Change `ENV_UNSET`, reserved names and nested eclasses. Check exports and absence independently. |
| FETCH | 18 | Log requests to a local mirror and origin. Toggle restrictions, USE, renames and failed mirrors. Check requested paths, forbidden requests and final DISTDIR bytes. |
| BLOCK | 6 | Replay weak and strong blockers with the same installed versions. Record removal, build and merge order, including a failed replacement. |
| RETRY | 12 | Stop after each phase boundary. Race a related-root writer and an unrelated one. Verify exclusion, persisted state and invocation counts on resume. |
| STATE | 3 | Compare source and binary upgrades with the original ebuild removed. Check saved functions and variables in config, info and removal hooks. |
| REMOVE | 2 | For EAPIs 8–9, remove an IDEPEND provider after preinst. Exercise a real standalone removal in a disposable guest and reconcile §8.1 with table 8.1. A preview cannot exercise the hook. |
| CWD | 1 | For EAPI 7, omit S and toggle the conditions in §9.1.1. Record whether src_test runs, its working directory and exit status. Resolve §9.1.8 explicitly. |

## Investigate differences

The synthetic comparison with Portage 3.0.82.2 and pkgcore 0.12.47 produced
the following examples in each supported EAPI. The USE fixture declares
`a b c d e`. Only the listed flags are enabled.

| Input | Arise | Portage | pkgcore |
| --- | --- | --- | --- |
| `^^ ( ( a? ( b ) ) c )` with no flags | accept | reject | reject |
| `?? ( ( a? ( b ) ) c )` with only `c` | reject | accept | accept |
| `^^ ( a? ( b? ( c ) ) d )` with only `a` | accept | accept | reject |
| `~cat/lib-1.01` against `cat/lib-1.010-r1` | match | miss | match |
| `=cat/lib-1.01*` against `cat/lib-1.010-r1` | match | miss | miss |

`make compare-use-choices` prints a JSON example with the fewest enabled
flags for each distinct expression, edition and outcome. Of 2,304 selections,
96 differed with Portage and 294 with pkgcore. All 96 overlapped.
For versions, vary the trailing zero and revision independently. Check PMS
§3.2 and the operator rules in §8.2.6.1 (7) or §8.3.1 (8–9).

For each difference, save the smallest input, tool revisions, exact outputs,
PMS section and reasoning. Classify it as an Arise defect, a difference
in another implementation, permitted variation, a fixture error or an
unresolved interpretation. Keep unresolved cases open. Repeat significant
library differences through the corresponding commands in disposable roots.
Keep Portage interoperability and Arise recovery results separate.

## Closing a review

1. Use `probe` for an existing test to challenge, `missing` for a coverage
   gap and `interpret` for unresolved wording. The case is a starting point.
2. Read the applicable edition. Derive expected behavior independently.
   Run a positive and a negative control. Show that the original defect or
   an intentionally altered implementation fails the test.
3. Add the regression to the [required cases](../../scripts/check_compatibility.py).
   Record the case, command, result, interpretation and evidence in a
   tracked test or review note. Set `Evidence` to the repository-relative path and `Status` to
   `checked` only for the references actually demonstrated.
4. Run `python3 -B scripts/pms_review.py WORK --require-closed` with the
   chosen filter. Run focused tests per change and the full suite at
   integration checkpoints.

## Before claiming compliance

The queue checks a frozen set of source references. A separate review must
cover tables, algorithms, exceptions, prose outside the keyword scan and
the earlier dispositions across chapters 2–14. Track additional findings
alongside this baseline. Review every supported edition independently.
Keep the exact HTML snapshots identifiable by SHA-256.

| Edition | SHA-256 of the source HTML used for line numbers |
| --- | --- |
| [7](https://projects.gentoo.org/pms/7/pms.html) | `a3c117ed35bb001d0a8b4b6aff7901b650d6a237593ec6a2d8c4bf1f0175f970` |
| [8](https://projects.gentoo.org/pms/8/pms.html) | `0ace23e304d49b7b64e2cd4b991d4475e56ab291dca24bcf5717ddb8954dfe30` |
| [9](https://projects.gentoo.org/pms/9/pms.html) | `0aa364715238d4f6b4a844c47805199e217f264bae874d36fa146634e7ed0f78` |

Recheck the candidate from a clean checkout with a fetchable Gentooling
revision. Run `make test`, `make test-pms`, `make test-interop` and
`make test-recovery`. Repeat the worker matrix on split-usr, merged OpenRC
and merged systemd, plus Prefix lifecycle checks and the relevant Bash
versions. Publish results, skips and unresolved questions separately.
