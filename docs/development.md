# Development

## Build and test

```sh
make build
make static
make test
make test-race
make test-coverage
make test-live-portage-compile
make test-integration
make vet
```

Requirements: Go 1.26.3+ and Linux.

The Gentoo ebuild produces a static recovery binary by default. The opt-in
`pie` USE flag selects Gentoo's normal position-independent hardening tradeoff.
The ordinary suite uses temporary roots and includes local HTTP listeners and
capability-dependent subprocess tests. Live reference comparisons are opt-in
and timeout-bounded. It includes deterministic large-state performance guards for
the independent validator; live correctness-equivalent comparisons against
`emerge` remain release gates. See
[`testing/TEST_LANES.md`](testing/TEST_LANES.md).

## Diagnostic standard

Make difficult problems understandable. Apply these questions to every
command, including successful checks, partial results, and recovery previews.

1. **What happened?** Lead with the outcome and whether the user needs to
   act. Name the affected package, file, or setting. Say what changed and
   what remains pending.
2. **Why?** Show the evidence that explains the result. If the cause is
   uncertain, say what the check could establish and what it could not.
3. **What can I safely do next?** Give the smallest useful check or preview.
   Preserve the user's target root and configuration. Test a proposed fix
   against the current state when possible. Say which checks passed and
   disclose removals, deferred work, and unresolved issues.
4. **How will I know it worked?** Give a follow-up check and describe the
   expected result. A successful preview only establishes that a plan
   passed its checks.

For example, if `doctor linkage` cannot read a library, name the path and
explain the permission error. Ask the user to check access and rerun
`arise doctor linkage` against the same root. The path should disappear
from the unreadable list. Only then can the scan assess that file.

Keep essential risks and new failures visible by default. Group repeated
findings and offer `--verbose` for the full evidence. Give scripts a stable
[JSON contract](json.md) and exit status. When reviewing output changes,
check the normal, verbose, and JSON forms where supported. Include a case
where incomplete evidence would make a confident recommendation unsafe.

### Actionable execution errors

Preserve the actual cause and log location. Internal wrapper names belong
in verbose output. Add a typed error implementing `diagnostic.Reporter`
where the cause and recovery action are known. Preserve underlying errors
with `%w` or `errors.Join`.

Do not suggest rerunning an installation when its files and database have
already been committed. Report failed follow-up work as such. If automatic
rollback fails, direct the user to inspect recovery status before applying
recovery. Concurrent failures must retain every package's cause and log.

Test default and verbose CLI output, cause preservation, and the real producer
of the error. A formatter test alone does not establish that build or install
failures actually reach it.

## Architecture

```text
cmd/arise/           CLI entry point
internal/
  atom/             Gentoo atom and version parser
  binpkg/           XPAK/GPKG packages, indexes, and recovery capture
  depstring/        Dependency expression parser
  distfiles/        Manifest parsing and artifact verification
  executor/         Dependency-aware action scheduler
  graph/            Dependency graph construction
  ingest/           Metadata indexing into BadgerDB
  journal/          Durable package transaction journal
  merge/            DESTDIR merge, VDB writing, and collision detection
  metadata/         md5-cache parsing and package metadata
  perf/             Correctness-gated benchmark reports
  phaseproto/       Versioned isolated Go-to-Bash ebuild protocol
  portage/          Portage configuration parsing
  rebuild/          Fetch, build, and merge pipeline
  resolve/          Dependency resolver with backtracking
  search/           Indexed package search
  snapshotstore/    Immutable snapshot publication and retention
  sync/             Repository synchronization
  vdb/              Installed package metadata and ownership
  world/            World and system set management
```

The remaining internal packages provide focused query, recovery, configuration,
audit, and compatibility primitives. Package documentation and tests are the
authoritative implementation-level reference.

## Architecture decisions

Keep the complexity ratchets in `scripts/check-complexity.sh`: average at most
7.87, at most 19 functions over 50, and no function over 215. Refactors require
wall-clock benchmarks, allocations and production-style resolver timings.
Reject cosmetic complexity improvements that add overhead or hide branches
without improving the structure. Correctness and durable transaction behavior
remain required.

Durable architectural choices and their tradeoffs are maintained as
[architecture decision records](adr/README.md). Add an ADR when a decision is
likely to be questioned later, crosses package boundaries, establishes a
project-wide engineering priority, or deliberately accepts a significant cost.
Implementation details that are obvious from one package do not need an ADR.

## Environment

| Variable | Purpose |
|---|---|
| `PORTDIR` | Default repository path; overridden by `--repo` |
| `PORTAGE_CONFIGROOT`, `ROOT`, `SYSROOT`, `BROOT` | Portage root selectors |
| `DISTDIR`, `PKGDIR`, `PORTAGE_TMPDIR` | Storage and build paths |
| `NO_COLOR`, `NOCOLOR`, `TERM=dumb` | Disable automatic colored output; `TERM=dumb` also disables animated terminal progress |
| `USE`, `FEATURES`, policy and toolchain variables | Allowlisted one-shot Portage configuration |

Arise evaluates the declarative shell-assignment subset used by normal Portage
configuration. It does not execute arbitrary shell functions, conditionals,
command substitutions, or sourced scripts.

Arise reads `/etc/portage` as shared Gentoo policy, while Arise-specific
settings belong under `/etc/arise`. See
[`configuration-layout.md`](configuration-layout.md) for path ownership.

## Project website

[GitHub Pages](https://airencracken.github.io/arise/) publishes the site
after a successful build on master. Pull requests run the build and checks
without deploying. To preview with Python 3.13 and Node.js, run these
commands from the repository root in a virtual environment.

```sh
python -m pip install -r site/requirements.txt
python site/build.py
python site/test_site.py
node --check site/assets/site.js
python -m http.server --bind 127.0.0.1 --directory site/_site 8000
```

The build replaces the generated `site/_site` directory. Edit the README
for installation steps and benchmark data, the guides in `docs/` for
recovery and compatibility, and `docs/releases/` for release history.
The command reference reads `cmd/arise/help.go` and the
[tool equivalents](tool-equivalents.md) tables. Keep all URLs relative
to the project directory. The build runs separately from the Go package
and adds no dependencies to Arise.

The site serves Inter Latin from `@fontsource-variable/inter` 5.3.1
under the [SIL Open Font License](../site/assets/Inter-LICENSE.txt).

### Refresh the dashboard videos

On a Gentoo host with Bubblewrap, Python 3.11 or newer, pyte, Pillow,
fontconfig, DejaVu Sans Mono, and FFmpeg with libx264, run
`make tui` and then `python3 -B site/record_dashboard.py`. The recorder
drives the real dashboard in an isolated root with sample ebuilds, merge
times, and a protected config update. It holds each screen for reading.
Review the MP4s, posters, and transcripts in `site/assets/dashboard/`
together, then rebuild and test the site. The site build uses the checked-in
recordings and needs no terminal or video tools.

## Further reading

- [Test lanes](testing/TEST_LANES.md), [coverage](testing/COVERAGE.md) and [release process](../misc/RELEASE.md)
- [Architecture decisions](adr/README.md), [library boundary](library-roadmap.md) and [design notes](planning/README.md)
- [Compatibility](../COMPATIBILITY.md), [search parity](eix-search-parity.md) and [open work](../PUNCHLIST.md)
- [Fresh stage3 procedure](fresh-stage3.md) and [Handbook addendum](handbook-addendum.md)
- [Current measurements](performance-results.md) and [audit reports](audits/README.md)

Run `./support/check-docs.sh` after editing documentation. Check the
published guides locally with `python3 site/build.py` and
`python3 site/test_site.py`.
