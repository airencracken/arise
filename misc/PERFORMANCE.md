# Arise performance comparisons

Arise performance claims must be correctness-gated. A comparison is valid only
when both tools run against the same repository, profile, Portage configuration,
installed state, cache mode, and requested operation, and their normalized
results are equivalent.

## Harness

Build the standalone harness:

```sh
make perf-harness
```

Run a workload and identify the immutable snapshot used by both commands:

```sh
./arise-perf \
  -workload misc/perf-smoke.json \
  -snapshot 'gentoo-commit+profile+vdb-digest' \
  -output /tmp/arise-perf.json
```

The command exits unsuccessfully if any paired result is not equivalent. The
JSON report records raw samples, median and p95 wall time, user/system CPU,
maximum RSS, block I/O, output hashes, exit codes, speedup, host runtime data,
cache-file footprint, and the caller-supplied snapshot identity.

It also exits unsuccessfully when median speedup is below `min_speedup`, which
defaults to `1.0`. Real milestone workloads should use higher budgets wherever
Arise should have a decisive architectural advantage. A case marked
`report_only` still requires equivalent output and records the speed comparison,
but does not fail on speed; this is used for aspirational portage-utils targets.
Only harness self-tests may set the budget to zero.

`make perf-smoke` checks the harness itself. It is not an Arise-versus-Portage
performance claim.

Prepare a user-owned index for repository-query workloads with:

```sh
make perf-prepare
```

This writes `/tmp/arise-perf-data`; it does not alter the system Arise index.

Current measured claims and their evidence links live in `README.md` and
`BENCHMARK_MATRIX.md`. Dated resolver and damaged-world results remain under
`docs/evidence/`; this methodology document intentionally does not promote one
old host snapshot as the current performance state.

## Find difficult packages in a Gentoo tree

Generate a workload once and review it before running either build. The
generator reads the repository's md5-cache without sourcing ebuilds. It
does not change the active profile, repositories, VDB or Arise index.

```sh
./arise-perf -discover /var/db/repos/gentoo -keyword amd64 -per-metric 2 \
  -arise ./arise > tree-workload.json
./arise-perf -workload tree-workload.json -snapshot "$snapshot" \
  -timeout 1h -output tree-results.json
```

Set `snapshot` to the identity of the shared inputs first. Discovery adds
a digest of the cache paths and bytes to the workload name. The digest
does not cover the installed system, overlays, configuration or indexes.
The discovery directory selects the test cases. Both tools still use
their configured repositories and indexes at run time. Verify those
inputs before using a report for a performance claim.

The default suite searches for Firefox, Qt, Rust, Python, lib and a
deliberate miss. It compares full category/package keys, including
duplicates. Portage's `%@` prefix selects regular expression search
across the full key without fuzzy matching. Package sets are excluded.
The default search includes keys known only to the installed database. A search
miss also currently returns different exit codes.

For planning, the generator selects up to two distinct packages per
metric, with an exact KEYWORDS token match. Use `-keyword '~amd64'` for
testing candidates. It ranks distinct parseable dependency names,
any-of groups, REQUIRED_USE tokens, IUSE entries, blockers and slot
bindings, in that order. Ties use lexical CPV order. Each package gets
at most one case. Dependency counts span all five dependency fields,
including inactive branches. The scores describe metadata size and
shape. They do not measure the number of choices actually explored.

Each plan requests the exact version in pretend mode. Arise has a
25-second resolver budget in this exploratory suite. Both commands
disable news bookkeeping. There is one warmup and three timed pairs,
alternating the first command. Review rejected cases even when the
harness exits 1. A mask, conflict, timeout or differing plan is useful
evidence when looking for bugs. It cannot establish a speedup.

## Compare the same searches with eix

A stale index can return the right count with the wrong keys. Use a fresh
private cache and the same repositories as Arise. In this example the
legacy `/usr/portage` path is excluded. Adapt that exclusion to your
repository layout. Run in a scratch directory alongside the binaries
and the generated `tree-workload.json`.

```sh
eix-update -o ./private.eix -x /usr/portage || exit 1
jq --arg cache ./private.eix '
  .name += "-eix" | .runs = 11 | .warmups = 2 |
  .cases |= map(select(.normalize == "search-package-keys") |
    .arise.args[-1] as $q |
    .arise.args |= ["--search-repo-only"] + . |
    .reference = {tool:"eix", path:"eix", version_args:["--version"],
      args:["--cache-file",$cache,"--only-names","--category-name",$q]} |
    if $q == "arise-no-such-package-87654321" then .normalize = "search-miss" else . end)
' tree-workload.json > eix-workload.json || exit 1
./arise-perf -workload eix-workload.json -snapshot "$snapshot" -output eix-results.json
```

## Workload format

```json
{
  "name": "example",
  "warmups": 1,
  "runs": 7,
  "cases": [
    {
      "name": "operation-name",
      "normalize": "sorted-lines",
      "min_speedup": 1.0,
      "report_only": false,
      "arise": {
        "path": "./arise",
        "args": ["installed", "--versions"],
        "cache_paths": ["/var/lib/arise/data"]
      },
      "reference": {
        "tool": "eix",
        "path": "reference-command",
        "args": ["equivalent", "arguments"]
      }
    }
  ]
}
```

Normalization modes:

- `exact` trims surrounding whitespace and compares the remaining output.
- `sorted-lines` additionally trims and sorts lines before comparison.
- `package-names` compares sorted package-name components, allowing a tool that
  prints `category/package` to be compared with one that prints only `package`.
- `search-package-names` extracts package names from Arise, eix, or emerge
  search output while ignoring headings and descriptive fields.
- `search-package-keys` compares sorted category/package keys from Arise
  and emerge. It excludes sets and preserves category distinctions.
- `search-miss` requires status 1 and empty stdout and stderr on both
  sides, including warmups. Use it only for known Arise and eix misses.
- `package-plan` parses Arise's versioned JSON plan or emerge's verbose pretend
  output into the same deterministic action records, including CPV, slot, subslot,
  repository, action, merge type and effective USE. Use it for resolver timing;
  exit-code equality is not sufficient evidence of plan equivalence. Incomplete
  and explicitly unverified plans fail the comparison.
- `exit-code` compares exit behavior only. It is suitable for harness smoke
  tests, not feature-parity or release-performance claims.

All modes except `search-miss` require status zero in warmups, timed
commands and validation before reporting a speedup. The report keeps failed samples, marks the comparison
unsuccessful and sets speedup to zero.

Each command may name its `tool` and provide `version_args`; the resolved path
and first version-output line are stored in the report. Environment entries can
be supplied as an `env` string array on either command.
Commands are executed directly without a shell.

`cache_paths` lists files or directories whose regular-file sizes are summed
after the benchmark. Query comparisons against indexed tools must report both
cache footprints. Previous/snapshot caches not required by the measured query
are recorded separately rather than silently charged to either tool.

Index-build workloads may provide paired `arise_validate` and
`reference_validate` commands. Their normalized outputs—not incomparable build
logs—determine correctness. `reset_paths` removes only explicitly named paths
below the system temporary directory before each timed invocation, ensuring a
full-build sample does not reuse or accumulate prior database state.

`misc/perf-emerge-index.json` redirects Portage's dependency cache entirely to
`/tmp`, but `emerge --metadata` still requires portage-group/root authority.
Run that workload through the project's root benchmark workflow; do not weaken
Portage permissions or grant untrusted users membership merely to benchmark it.

## Benchmark policy

- Store workload definitions in version control.
- Record how the snapshot identity was generated.
- Do not compare synthetic Arise state with live Portage state.
- Report cold, warm, and incremental results separately.
- Use enough runs to make median and p95 meaningful.
- Investigate result differences before looking at speedup.
- Treat `portage-utils` q commands as aspirational native-speed targets: Arise
  should be on par or faster and must report losses honestly, but those losses
  do not fail builds. Decisive, enforced wins remain focused on emerge and eix.
- Never publish a speedup from an `exit-code`-normalized workload.
- Use `package-names` only when category ambiguity is impossible or separately
  checked by the workload.
- Keep raw JSON reports for significant milestone decisions.
