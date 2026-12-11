# Arise

Arise is an experimental package manager for Gentoo Linux. It combines search,
dependency resolution, repository sync, installed-package inspection, source
builds and recovery in a statically linked Go binary. It reads your existing
`/etc/portage` configuration and uses familiar package atoms.

Releases are testing-keyworded for `~amd64`. Keep Portage installed for reference
and recovery. See the [compatibility matrix](docs/compatibility/PORTAGE_COMPATIBILITY_MATRIX.md)
for supported and incomplete workflows.

## Install

Add the [overlay](https://github.com/airencracken/arise-overlay):

```sh
eselect repository add arise-overlay git \
  https://github.com/airencracken/arise-overlay.git
emaint sync -r arise-overlay
```

Accept the testing keyword in `/etc/portage/package.accept_keywords/arise`:

```text
sys-apps/arise ~amd64
sys-apps/arise-bin ~amd64
```

Install the prebuilt static binary, or use `sys-apps/arise` for a source build:

```sh
emerge --ask sys-apps/arise-bin
```

The two packages are mutually exclusive. Source releases build offline from a
verified vendor archive; the optional `pie` USE flag selects a PIE build.

To update a source installation from an older Arise with broken phase state,
bootstrap the replacement using Portage:

```sh
emaint sync -r arise-overlay
emerge -1 =sys-apps/arise-0.0.64
arise index
```

The final command refreshes Arise's metadata index after Portage synchronizes
the overlay; installing Arise does not refresh that index automatically.

## Use

```sh
arise sync
arise search firefox
arise query --versions www-client/firefox
arise installed --owner /usr/bin/gcc
arise inspect sys-devel/gcc
arise profile show --explain
arise profile list
arise history --since 7d
arise history stats firefox
arise --pretend install app-editors/vim
arise --pretend --verbose --update --deep --newuse @world
arise dispatch-conf
arise news display
arise recover status
```

`sync` and `index` evaluate uncached overlay metadata with an isolated Bash
worker. Run `arise index` after upgrading to refresh existing entries. Git sync
honors repository `clone-depth` and `sync-depth`; `0` requests full history.

For new checkpoints, `arise --resume` restores build, binary package,
signature and job settings. Resume with the original root, VDB, world file
and Portage configuration. Arise resolves the remaining packages again.

Create a local diagnostic bundle with `arise bug-report --output arise-bug-report`.
The [bug-report guide](docs/bug-report.md) explains collection and redaction.
Use `arise help`, `man arise` or the [documentation index](docs/README.md) for
command details.

`arise history` reads merge, removal, and sync history from Portage-compatible
logs, including rotated gzip/bzip2 files. Use `--show-estimates` on an install
or pretend plan for historical timings and a dependency-aware parallel ETA.
See [history and timing](docs/history.md) for filtering, JSON, and estimate limits.

`arise profile show` displays inherited profile defaults and policy;
`--explain` includes their ordered source contributions and `--json` emits a
versioned report. `arise profile list` finds advertised profiles for the active
architecture; `arise profile diff REPOSITORY:PROFILE` shows what changes with
another profile. See [profile inspection](docs/profile-inspection.md) for scope
and examples.

## Correctness and performance

Arise validates a proposed package plan against an independently constructed
final state before execution. Transactions use verified sources, isolated build
phases, collision checks, durable journals and serialized filesystem/VDB
commits. Recovery guarantees and unsupported boundaries are described in the
[compatibility matrix](docs/compatibility/PORTAGE_COMPATIBILITY_MATRIX.md).

### Warm-cache benchmarks

On December 11, 2026, Arise `1aced10` previewed a Nano reinstall in
**389 ms**, **5.62× faster than Portage**. Both tools selected the same
version, slot, repository and USE flags. The plan comparator verified
equivalent final states.

| Workload | Arise `7d54641` | Arise `1aced10` | Portage 3.0.82.2 |
|---|---:|---:|---:|
| Firefox search, 7 packages | 37 ms | 36 ms | 797 ms |
| Python dependency search in app-arch, 8 names | 2.123 s | 32 ms | — |
| Firefox name and description search, 14 names | 1.807 s | 767 ms | — |
| Nano reinstall, 1 action | 398 ms | 389 ms | 2.185 s |
| Deep world update, 155 actions | 1.519 s | 998 ms | — |

The two Arise builds produced identical search output and matching plan and
state hashes. The world preview took **34% less time**. Portage selected 131
actions and Arise added 24 reinstalls, so the world comparison above covers
Arise only. Each cell shows the median of five warm runs on one Gentoo
workstation. See the [method and limitations](docs/performance-results.md)
and [raw samples](docs/evidence/PERFORMANCE_FOLLOWUP_2026-12-11.json).

#### Earlier December 11 measurements

| Workload | Arise `cdba3bb` | Arise `dea9afe` | Portage 3.0.82.2 |
|---|---:|---:|---:|
| Firefox search, 7 packages | 321 ms | 38 ms | 795 ms |
| Nano update, no changes | 1.108 s | 363 ms | 2.143 s |
| Nano reinstall, 1 action | 1.166 s | 419 ms | 2.245 s |
| Deep world update | 4.120 s | 1.515 s | 21.107 s |

The world plans differed. Arise `dea9afe` selected all 131 Portage actions
plus 24 rebuilds of packages built by older Arise workers. Both plans passed
validation. The table shows median wall times for searches and previews on
one Gentoo workstation. It excludes compilation and installation.

See [performance results](docs/performance-results.md) for the method,
[raw samples](docs/evidence/PERFORMANCE_AUDIT_2026-12-11.json) and earlier
measurements, including the 0.0.42 world-update blocker fix.

## Build and contribute

Requires Linux and Go 1.26.3 or newer:

```sh
git clone https://github.com/airencracken/arise.git
cd arise
make build
make static
make test
make vet
```

See the [development guide](docs/development.md), [open work](PUNCHLIST.md) and
[0.0.64 release notes](docs/releases/0.0.64.md). Arise is maintained by one
developer with AI assistance. Portage, Gentoo, eix, Gentoolkit, portage-utils and
pkgcore/pkgcheck provide the reference behavior and comparison tools.

GPL-3.0. See [LICENSE](LICENSE).
