# Profile stacking audit

**Scope** — The 18 STACK references in [the queue](pms-review.tsv) cover
§5.3.1 in [PMS 7](https://projects.gentoo.org/pms/7/pms.html#x1-560005.3.1),
[PMS 8](https://projects.gentoo.org/pms/8/pms.html#x1-560005.3.1), and
[PMS 9](https://projects.gentoo.org/pms/9/pms.html#x1-580005.3.1).
Each edition has six references. All three support profile-defined IUSE
and ENV_UNSET. The final profile values are checked in each edition.

## Reproduce

```sh
go test -count=1 ./internal/portage -run '^TestPMSProfile(Corpus|Stacking|IncrementalGroups)$'
python3 -B scripts/pms_review.py STACK --require-closed
```

The [reader test](../../internal/portage/profile_stacking_test.go) creates
one directory per layer. It checks configuration loading and inspection
in both Arise and Gentooling. All four paths share the evaluator.
The [114 inputs and expected results](https://github.com/airencracken/gentooling/blob/f70593c73f815462911cdc5013041070a5d08cb0/pmscheck/profile.go)
per edition are independent of it. The [manifest](../../scripts/check_compatibility.py)
requires all 342 individual outcomes. Empty assignments must be present.

| §5.3.1 reference in each edition | Evidence under `TestPMSProfileCorpus/<EAPI>` |
| --- | --- |
| Combine parent-first, remove earlier tokens, and reset | Each incremental variable has `append`, `empty`, `remove`, `readd`, `reset`, `clear`, `repeat`, `remove-all`, `early-minus`, `self`, and `self-remove` controls. |
| Stack the five unconditional variables | USE, USE_EXPAND, USE_EXPAND_HIDDEN, CONFIG_PROTECT, and CONFIG_PROTECT_MASK have 55 cases per edition. |
| Stack implicit and unprefixed declarations | IUSE_IMPLICIT, USE_EXPAND_IMPLICIT, and USE_EXPAND_UNPREFIXED have 33 cases. |
| Stack ENV_UNSET | Eleven cases check its list. Actual suppression in phase environments belongs to ENV. |
| Exclude ordinary variables from incremental handling | `ordinary/literal` retains whitespace, `-*`, and negative-looking text. `ordinary/values` replaces a USE_EXPAND_VALUES list. |
| Later ordinary assignments replace earlier ones | `ordinary/replace`, `ordinary/empty`, and `ordinary/reference` distinguish replacement from explicitly referring to the previous value. |

Six `groups` cases cover prefixed and unprefixed groups,
late declaration, removal, and overlapping membership. Four more cases cover explicit self-references, repeats, resets, and embedded references. The fixtures isolate
one rule at a time. They do not validate a whole profile or manager-specific
variables such as FEATURES.

## Regression and controls

On 2026-12-16 the previous evaluator lost the second copy in all nine
`repeat` cases. After fixing that, both Arise readers still collapsed
duplicates in the eight non-USE lists. Both paths now preserve repeated
tokens until removal. For USE the configuration APIs expose one policy
decision per flag including explicit disables. The substitution check
also observes the complete enabled list before policy projection.

Gentooling checks 3,125 five-token histories against independent forward
deletion. In separate temporary Go overlays the corpus caught all nine
faults below. Each count is the number of failing examples out of the original 91.

| Deliberate fault | Failures |
| --- | ---: |
| Ignore reset | 19 |
| Ignore named removals | 31 |
| Collapse repeated tokens | 9 |
| Append ordinary assignments | 5 |
| Skip group reclassification | 2 |
| Substitute USE policy decisions | 3 |
| Omit ENV_UNSET, IUSE_IMPLICIT, or CONFIG_PROTECT from the incremental list, tested separately | 9 each |

## How references expand

A child can copy a value assigned earlier in the file or inherited from
a parent. See §5.2.4 in [PMS 7](https://projects.gentoo.org/pms/7/pms.html#x1-470005.2.4),
[PMS 8](https://projects.gentoo.org/pms/8/pms.html#x1-470005.2.4), and
[PMS 9](https://projects.gentoo.org/pms/9/pms.html#x1-480005.2.4).
Section 5.3.1 describes parent-first stacking. Neither section explicitly
defines when a subsequent substitution observes the combined list.

Arise and Gentooling expose the current stacked list. A standalone
reference to the same list supplies its inherited tokens once. Previously
`USE="${USE} xattr"` added the parent twice. A further assignment could
double the inherited list again. Explicit repeats such as `USE="$USE $USE"`
still supply two copies. Embedded references still form new tokens.
A 64-step test checks that carrying the list forward preserves explicit
duplicates, disables, and the original expansion shown by inspection.

The [comparison](DIFFERENCES.md#profile-substitutions) checks what a
later assignment reads. It does not decide which manager implements the
only valid interpretation. Check package USE and the enabled flag set
separately before changing a profile.

## Reuse outside Arise

In Gentooling at `f70593c` run the following commands.

```sh
go test . -run '^TestProfile(StackCorpus|TokenHistories)$'
go run ./cmd/pmscheck -op profile-stack -export > profiles.jsonl
go run ./cmd/pmscheck -cases profiles.jsonl -- /path/to/adapter
```

The [adapter protocol](https://github.com/airencracken/gentooling/blob/f70593c73f815462911cdc5013041070a5d08cb0/cmd/pmscheck/README.md#profile-stacking)
uses JSON Lines. The evaluator and the Go corpus need no installed Gentoo
tree, Python runtime, or root privileges.
