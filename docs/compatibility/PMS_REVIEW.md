# Finishing the PMS audit

Target EAPIs 7, 8, and 9. See the [release criteria](PMS.md#release-criteria).
The [queue](pms-review.tsv) preserves the 175 open references at Arise
`ed86349`. Repeated wording across editions counts several times. One
experiment can answer several questions.

All 175 follow-ups and the [chapter review](#review-prose-by-chapter) are complete.

## Audits

- [EAPI declarations](PMS_EAPI.md), [repository layout](PMS_TREE.md)
  and [USE assertions](PMS_USE.md)
- [Profile policy](PMS_PROFILE.md), [profile stacking](PMS_STACK.md)
  and [phase environments](PMS_ENV.md)
- [Source downloads](PMS_FETCH.md), [working directories](DIFFERENCES.md#source-phase-directories)
  and [installed environments](PMS_STATE.md)
- [Blockers](PMS_BLOCK.md), [standalone removal](PMS_REMOVE.md)
  and [interrupted upgrades](PMS_RETRY.md)

## Verify the completed queue

All 175 follow-ups have evidence. The [profile comparison](DIFFERENCES.md#profile-substitutions)
records the interpretation used for substitutions. The [release criteria](PMS.md#release-criteria)
still apply.

## Conformance review

The [prior inventory](pms-prior.tsv) accounts for 881 other occurrences
of `must`, `shall`, and `should`. Together the two files cover 1,056
locations. Line and occurrence identify a word in the frozen HTML,
including repeated words in the same line.

| Edition | Source references | Tables | Algorithms | Listings |
| --- | ---: | ---: | ---: | ---: |
| 7 | 345 | 59 | 13 | 11 |
| 8 | 348 | 66 | 13 | 13 |
| 9 | 363 | 71 | 12 | 13 |

Of these references, 589 cite ordinary tests. Another 24 require
[guest checks](PMS.md#check-installed-files) for ownership or security
labels. The other 443 have separate dispositions, including rules for
ebuild and repository authors, legacy behavior, and explanatory wording.
The [numbered material](pms-structures.tsv) maps each caption to related
test families by edition. A range like `3.1-7` means `3.1` through `3.7`.
A dash means the item is absent from that edition.

Run the [checker](../../scripts/pms_audit.py) from the repository root.
Put the three HTML files matching the hashes below in `spec/`. Keep the
Go exit status and use the events only after a successful run.

```sh
python3 -B scripts/pms_review.py --require-closed
GOFLAGS="-p=3 -parallel=10 -json" make -s test TEST_TIMEOUT=480s > events.jsonl &&
    python3 -B scripts/pms_audit.py --spec-dir spec --require-reviewed-prose --events events.jsonl \
        --observations observations.jsonl
python3 -B scripts/compare_profile_stacking.py > profile-results.json
```

With no arguments the checker validates local inventories. The options
above verify frozen sources and test results. Add `--guest-log guest.log`
for a verbose guest run containing `SELinux enforcing 1` followed by the
ownership and label tests. All six subtests must pass once each.

The review matched all source locations and 271 numbered captions.
Both guest tests passed on ext4 with a minimal enforcing policy on all
three EAPIs. A full Gentoo SELinux build is still open. The worker matrix
passed 1,145 cases on each of the split-usr host and the merged OpenRC and
systemd stage3 roots. See the [environment checks](PMS.md#compare-alternate-environments).

A separate configuration check selected amd64 23.0 Hardened profiles
with and without SELinux on copies of both stage3 configurations.
Arise and Portage agreed on `ARCH`, `CHOST`, `PROFILE_IS_HARDENED`,
`PAX_MARKINGS`, and the sets of `USE` and `BOOTSTRAP_USE` flags in all
four cases. Portage reported a missing SELinux module in both SELinux
variants. The [Hardened follow-up](../../PUNCHLIST.md#compatibility-and-operations)
covers package choices, upgrades, and recovery on installed systems.

The [phase variable audit](PMS_ENV.md#phase-variable-matrix) checks
955 required values against tables 11.1 (7 and 8) and 11.2 (9).
The [package move audit](PMS_STATE.md#package-moves-and-binary-installs)
checks identity and flag consistency when binaries change roots and
installed packages move. The [shared root runs](PMS_STATE.md#alternating-managers)
cover both directions of a source upgrade, downgrade, move, and removal
with Arise and each of Portage and pkgcore. The 12 runs count as interoperability evidence.
They do not change the number of reviewed PMS references.

## Table values and exceptions

The [table inventory](pms-cells.tsv) records the active row in each
EAPI panel, the dependency and root tables, and the scope and consistency
columns of the variable tables. A split panel can have its own EAPI
selector. The inventory excludes decorative padding, older EAPI rows,
and prose descriptions. Footnote numbers stay attached to the values.

| Edition | Tables | Values | Observed | Permission | Inactive | Qualifier occurrences |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 7 | 59 | 194 | 169 | 13 | 12 | 102 |
| 8 | 66 | 223 | 198 | 13 | 12 | 102 |
| 9 | 71 | 233 | 207 | 13 | 13 | 113 |

Find an entry in the [assertions index](pms-assertions.tsv) by EAPI,
table, row, and column. The last two fields name the Go package and
test. For example, run `go test -v ./internal/phaseproto -run '^TestPMSQueryDomains$/^9$'`
to check the three query roots and rejection of unsupported options.

- **Observed** covers 574 values checked through EAPI flags or behavior.
  For table 8.2 the fixture checks host and target tuple routing and
  executes native tools. It does not validate every target ABI.
- **Permission** covers 39 cases where the specification allows values
  to vary between phases. A constant value can also be valid.
- **Inactive** covers 36 historical variable entries and the EAPI 9
  `domo` destination. Tests check that the variable is absent or the
  command is banned. They cannot exercise an obsolete destination.

The audit compares the inventory with the frozen HTML and requires
exactly one matching observation from each listed case for each value.
The optional `--observations` export requires a new output file.
From the Arise checkout, verify that export with Gentooling's checker.

```sh
go run github.com/airencracken/gentooling/cmd/pmstables \
    docs/compatibility/pms-cells.tsv < observations.jsonl
```

Other implementations can supply their own JSON Lines. Each object
has the string fields `eapi`, `table`, `row`, `column`, `value`, and
`kind`. The checker compares keys and values, validates the kind, and
rejects missing or repeated entries. Arise additionally verifies the
kind, package, case, and successful test event against its index.

The [conditions inventory](pms-conditions.tsv) tracks occurrences of
`except`, `exception`, `exceptions`, `excluding`, `unless`, `otherwise`,
and `however` in chapters 2 through 14. Several words can point to the
same rule. Of 317 occurrences, 260 concern the manager, six need guest
ownership checks, 29 address ebuild authors, and 22 provide context.
For example, the cycle allowance in table 8.1 of PMS 7 has a runtime
cycle test. Editions 8 and 9 instead distinguish source and binary
prerequisites for `pkg_setup`.

The [footnotes](pms-footnotes.tsv) cover all 17 notes in the three
editions. The [prose inventory](pms-prose.tsv) covers 97 occurrences
of `always`, `never`, `guarantee`, and its inflections, `forbidden`,
`prohibited`, and `is an error` outside numbered tables. These inventories
overlap. Several entries can describe the same behavior.

Read `Review` for the interpretation and `Cases` for the exact tests.
A dash marks author guidance or context. Together these three inventories
require 374 distinct host cases plus guest ownership checks. To reproduce
the patch and case-sensitive helper checks, run

```sh
go test -count=1 ./internal/phaseproto -run '^TestPMS(PatchFailure|QueryDomains|LiteralOptions)$'
```

The audit verifies locations and test results. Inspect the assertions to
decide whether they cover each applicable branch.

## Original work order

Each row names a queue filter. The counts describe the starting inventory.
Finish one behavior across the applicable EAPIs before changing subjects.

| Work | References | Experiment and observable result |
| --- | ---: | --- |
| EAPI | 30 | Run the sentinel fixture. Trace comparisons through helper calls and external readers. Introduce a numeric ordering check and show the audit detects it. |
| USE | 15 | Compare nested and inactive alternatives. Follow a failed assertion through search, resolver, replay, and binary install. Verify that no phase starts. |
| TREE | 36 | Repeat [tree changes](../../internal/integration/tree_readers_test.go) with a mounted root, a link before `..` and a missing master. Check ordered, version-limited slot moves against the resulting VDB and world. |
| PROFILE | 17 | Vary the owning repository, unsupported parents, and stable keywords. Compare the system set and final forced, masked, and default flags with algorithm 5.1. |
| STACK | 18 | Challenge [both profile readers](../../internal/portage/profile_stacking_test.go) with removal, reset, redeclaration, and delayed expansion groups. Verify the value at substitution time. |
| ENV | 17 | Capture the shell and child process environment at phase entry. Change `ENV_UNSET`, reserved names, and nested eclasses. Check exports and absence independently. |
| FETCH | 18 | Log requests to a local mirror and origin. Toggle restrictions, USE, renames, and failed mirrors. Check requested paths, forbidden requests, and final DISTDIR bytes. |
| BLOCK | 6 | Replay weak and strong blockers with the same installed versions. Record removal, build, and merge order, including a failed replacement. |
| RETRY | 12 | Stop after each phase boundary. Race a related-root writer and an unrelated one. Verify exclusion, persisted state, and invocation counts on resume. |
| STATE | 3 | Compare source and binary upgrades with the original ebuild removed. Check saved functions and variables in config, info, and removal hooks. |
| REMOVE | 2 | For EAPIs 8–9, remove an IDEPEND provider after preinst. Exercise a real standalone removal in a disposable guest and reconcile §8.1 with table 8.1. A preview cannot exercise the hook. |
| CWD | 1 | For EAPI 7, omit S and toggle the conditions in §9.1.1. Record whether src_test runs, its working directory, and exit status. Resolve §9.1.8 explicitly. |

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
flags for each distinct expression, edition, and outcome. Of 2,376 selections,
96 differed with Portage and 300 with pkgcore. All 96 overlapped.
For versions, vary the trailing zero and revision independently. Check PMS
§3.2 and the operator rules in §8.2.6.1 (7) or §8.3.1 (8–9).

For each difference, save the smallest input, tool revisions, exact outputs,
PMS section, and reasoning. Classify it as an Arise defect, a difference
in another implementation, permitted variation, a fixture error, or an
unresolved interpretation. Keep unresolved cases open. Repeat significant
library differences through the corresponding commands in disposable roots.
Keep Portage interoperability and Arise recovery results separate.

## Closing a review

1. Use `probe` for an existing test to challenge, `missing` for a coverage
   gap, and `interpret` for unresolved wording. The case is a starting point.
2. Read the applicable edition. Derive expected behavior independently.
   Run a positive and a negative control. Show that the original defect or
   an intentionally altered implementation fails the test.
3. Add the regression to the [required cases](../../scripts/check_compatibility.py).
   Record the case, command, result, interpretation, and evidence in a
   tracked test or review note. Set `Evidence` to the repository-relative path and `Status` to
   `checked` only for the references actually demonstrated.
4. Run `python3 -B scripts/pms_review.py WORK --require-closed` with the
   chosen filter. Run focused tests per change and the full suite at
   integration checkpoints.

## Algorithms and variable descriptions

The [instruction map](pms-steps.tsv) links 598 numbered instructions in
38 algorithm entries and 108 variable descriptions to test cases. These
counts include repetitions across editions. Each instruction belongs
to exactly one reviewed range. The audit checks the ranges, descriptions,
and test names against the frozen editions and the run.

[PMS 9 §2.2](https://projects.gentoo.org/pms/9/pms.html#defined-eapis)
applies common rules to all listed EAPIs. Older editions preserve the
history. For instance, the [library comparison](DIFFERENCES.md#library-destinations)
explains why an EAPI 7 package follows current algorithm 12.4. The EAPI
still controls features explicitly listed in the tables.

## Review prose by chapter

The [passage inventory](pms-passages.tsv) finds text without searching for
specific words. It covers paragraphs, definitions, and list items in chapters
2–14. It omits headings, tables, floats, preformatted text, and appendices.
The [reader](../../scripts/pms_passages.py) records each passage’s starting
line and SHA-256 after joining inline text and collapsing whitespace.

All 2,732 passages have a recorded decision. The 1,863 manager passages
cite 2,157 distinct host tests. Another 48 cite guest checks, 162 address
authors, and 659 provide context. One passage can contain several rules.
The last section in each edition also captures trailing glossary and
reference text. Those 42 entries count as context.

| Chapter | Manager | Guest | Author | Context | Evidence |
| --- | ---: | ---: | ---: | ---: | --- |
| 2. EAPIs | 40 | 0 | 0 | 0 | [Header checks](PMS_EAPI.md) |
| 3. Names and versions | 49 | 0 | 0 | 7 | [Names and versions](PMS.md#check-names-and-versions) |
| 4. Repository layout | 186 | 0 | 33 | 12 | [Discovery and updates](PMS_TREE.md) |
| 5. Profiles | 165 | 0 | 11 | 21 | [Policy](PMS_PROFILE.md) and [stacking](PMS_STACK.md) |
| 6. Ebuild syntax | 7 | 0 | 5 | 0 | [Shell checks](PMS.md#compare-alternate-environments) |
| 7. Ebuild metadata | 205 | 4 | 14 | 30 | [Metadata probes](PMS_RESULTS.md#ebuild-metadata) and [userpriv](PMS_RESULTS.md#where-the-tests-ran) |
| 8. Dependencies | 259 | 2 | 5 | 15 | [USE dependencies](DIFFERENCES.md#use-dependencies) and [selection checks](PMS_RESULTS.md#dependencies) |
| 9. Ebuild phases | 200 | 18 | 15 | 12 | [Hook order](PMS_RESULTS.md#ebuild-phases) and [recursive make](DIFFERENCES.md#recursive-make) |
| 10. Eclasses | 34 | 0 | 0 | 3 | [Phase environment](PMS_ENV.md) |
| 11. Ebuild environment | 111 | 0 | 7 | 33 | [Profile changes](PMS_ENV.md#changing-profiles), [phase variables](PMS_ENV.md#phase-variable-matrix) and [exclusivity](PMS_RETRY.md#phase-guarantees) |
| 12. Commands | 539 | 0 | 57 | 340 | [Installation and staging](PMS_RESULTS.md#command-helpers) and [tool differences](DIFFERENCES.md#command-exit-status) |
| 13. Merging and unmerging | 54 | 24 | 15 | 27 | [Merge probes](PMS.md#check-installed-files) and [guest results](PMS_RESULTS.md#where-the-tests-ran) |
| 14. Metadata cache | 14 | 0 | 0 | 159 | [Cache comparisons](PMS_RESULTS.md#ebuild-metadata) and [digest tests](../../internal/metadata/md5dict_test.go) |

For `RESTRICT=userpriv` in PMS 7 section 8.2.8 and PMS 8–9 section 7.3.6, the `Userpriv` rows
cite both ordinary and restricted guest runs. The [full replay](PMS_RESULTS.md#replay-the-evidence)
requires `--userpriv-log` and checks all six credential probes and the 18 `PhaseAccess`
checks for privileged hooks in chapter 9. A host-only
run reports the missing guest evidence.

Chapter 13 distinguishes owner and mode checks (`Guest`) from SELinux
context checks (`Labels`). A full replay requires `--guest-log` for both.
Chapter 14 describes an optional positional cache. Arise ignores that
format and evaluates the source. The layout rows explain the format,
and the fallback tests cover stale or extra files.

To inspect a reopened passage, use the [frozen editions](#before-claiming-compliance).
Use a section number, a whole chapter such as `12`, or `all`.

```sh
python3 -B scripts/pms_audit.py --spec-dir spec --show-open 12.3.9
```

Read the surrounding section and check both sides of each rule. Record
the decision, scope, and exact test names in the TSV. Leave unresolved
passages open. Review the diff before updating `PASSAGES_HASH` in the
[audit script](../../scripts/pms_audit.py). Replay the [recorded checks](PMS_RESULTS.md#replay-the-evidence)
to verify that the cited tests ran. The following check fails while any
passage remains open.

```sh
python3 -B scripts/pms_audit.py --spec-dir spec --require-reviewed-prose
```

## Before claiming compliance

Compare the candidate with the [tested revision](PMS_RESULTS.md) and
recheck the [EAPI reader limits](PMS_EAPI.md) and [image helper limits](PMS_RESULTS.md#command-helpers).
Use these source hashes to reproduce the locations.

| Edition | SHA-256 of the source HTML used for line numbers |
| --- | --- |
| [7](https://projects.gentoo.org/pms/7/pms.html) | `a3c117ed35bb001d0a8b4b6aff7901b650d6a237593ec6a2d8c4bf1f0175f970` |
| [8](https://projects.gentoo.org/pms/8/pms.html) | `0ace23e304d49b7b64e2cd4b991d4475e56ab291dca24bcf5717ddb8954dfe30` |
| [9](https://projects.gentoo.org/pms/9/pms.html) | `0aa364715238d4f6b4a844c47805199e217f264bae874d36fa146634e7ed0f78` |

Recheck the candidate from a clean checkout with a fetchable Gentooling
revision. Run `make test`, `make test-pms`, `make test-interop`, and
`make test-recovery`. Repeat the worker matrix on split-usr, merged OpenRC,
and merged systemd, plus Prefix lifecycle checks and the relevant Bash
versions. Publish results, skips, and unresolved questions separately.
