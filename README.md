# Arise

Arise is an experimental package manager for Gentoo Linux. It combines search,
dependency resolution, repository sync, installed-package inspection, source
builds, and recovery in a statically linked Go binary. It reads your existing
`/etc/portage` configuration and uses familiar package atoms.

**Make easy things trivial. Make hard things possible.** Arise aims for
speed, accuracy, safety, and utility. Clear diagnostics are part of that
promise. When something goes wrong, Arise should explain what happened,
why, what you can safely do next, and how to check that it worked.

Our [long-term goal](ROADMAP.md#long-lived-installations) is to make it
pleasant to run the same Gentoo installation for a decade or more. An
upgrade should preserve your choices, explain what needs to change, and
give you a way back if it goes wrong.

If Python breaks, you can start with the [recovery guide](docs/rescue.md)
even on a system managed entirely by Portage.
If emerge runs but cannot resolve a world update, follow the
[stuck update walkthrough](docs/stuck-updates.md).

Releases are testing-keyworded for `~amd64`. Keep Portage installed for reference
and recovery. See the [compatibility matrix](COMPATIBILITY.md)
for supported and incomplete workflows. The [published release evidence](https://airencracken.github.io/arise/pms-results.html)
covers EAPIs 7–9, Portage interoperability, and recovery.

[Project site](https://airencracken.github.io/arise/) ·
[Documentation](https://airencracken.github.io/arise/docs.html) ·
[Command reference](https://airencracken.github.io/arise/commands.html) ·
[Recovery guide](docs/rescue.md) · [Benchmarks](https://airencracken.github.io/arise/benchmarks.html)

## Install

Add the [overlay](https://github.com/airencracken/arise-overlay).

```sh
eselect repository add arise-overlay git \
  https://github.com/airencracken/arise-overlay.git
emaint sync -r arise-overlay
```

Accept the testing keyword in `/etc/portage/package.accept_keywords/arise`.

```text
sys-apps/arise ~amd64
sys-apps/arise-bin ~amd64
```

Install the prebuilt static binary. For a source build, use `sys-apps/arise`.

```sh
emerge --ask sys-apps/arise-bin
```

The two packages are mutually exclusive. Source releases build offline from a
verified vendor archive. Enable `tui` on `sys-apps/arise` for the terminal
dashboard. The optional `pie` USE flag selects a PIE build.

To update a source installation from an older Arise with broken phase state,
bootstrap the replacement using Portage:

```sh
emaint sync -r arise-overlay
emerge -1 =sys-apps/arise-0.1.15
arise index
```

The final command refreshes Arise's metadata index after Portage synchronizes
the overlay. Installing Arise does not refresh that index automatically.

## Use

To find a command’s owner, run `arise commands emerge`. To see who uses a
library, try `arise libraries libssl.so.3`. Both searches read installed
package records and support `--json`. Compare a temporary USE change with
`arise explore media-video/ffmpeg --use=-x265 --plain`.

With the optional terminal build, try `arise explore @world` for read-only
USE experiments and `arise history --tui` for [live builds and timing
charts](docs/history.md#watch-merges-and-compare-build-times). From a source
checkout, run `make tui` and try `./arise-tui --pretend tui`. In Packages,
press `+` or `-` to stage changes and `P` to review them. Select a request
and press `d` to see which builds it adds. Both builds support
`arise draft preview NAME --without CATEGORY/PACKAGE`. See the
[dashboard and remote review guide](docs/dashboard.md).

| Goal | Command |
| --- | --- |
| Refresh repositories and index | `arise sync` |
| Preview a build against a [separate SDK](COMPATIBILITY.md#gentoo-prefix) | `ROOT=/mnt SYSROOT=/opt/sdk arise --pretend app-editors/vim` |
| Check a [Gentoo Prefix](COMPATIBILITY.md#gentoo-prefix) | `EPREFIX=/opt/gentoo arise info --value EROOT VDB_PATH` |
| Search available packages | `arise search firefox` |
| Explain an installed package’s USE flags | `arise --verbose installed --uses sys-apps/portage` |
| Look up a USE flag | `arise info --use-desc gentoo www-client/firefox:clang` |
| Find the owner of a file | `arise installed --owner /usr/bin/python3` |
| Preview an install | `arise --pretend install app-editors/vim` |
| Preview a world update | `arise --pretend --update --deep --newuse @world` |
| Review protected configuration files | `arise --pretend dispatch-conf` |
| Find the first issue to investigate | `arise doctor health` |
| See which packages finished in the last Arise run | `arise --verbose history transactions --limit 1` |
| See recent changes | `arise history --since 7d` |
| Compare this installation with its [last recorded world update](docs/stuck-updates.md#what-changed-since-the-last-world-update) | `arise history changes` |
| [Find missed migration instructions](docs/stuck-updates.md#review-a-news-migration) | `arise news plan --since 1y` |
| [Check live merge times](docs/history.md#check-a-running-merge) from another terminal | `arise history current` |
| [Find world selections with costly dependencies](docs/history.md#review-world-selections) | `arise audit world --sort indirect` |
| [Review large or slow builds](docs/history.md#review-world-selections) | `arise audit world --sort review` |
| [Estimate binary savings for the next update](docs/history.md#compare-an-update-plan) | `arise audit plan @world` |
| [Compare cached and hosted binaries](docs/history.md#compare-binary-packages) | `arise audit binary --binaries --binhost configured firefox` |
| [Find a missing intermediate version](docs/stuck-updates.md#find-a-missing-intermediate-version) in local Git history | `arise rescue history =app-misc/tool-3` |
| [Remove an app and review only its unused dependencies](docs/rescue.md#preview-targeted-cleanup) | `arise --pretend remove --with-deps games-engines/minetest` |
| Export a removal preview | `arise --pretend depclean --after-deselect cat/pkg --graph mermaid` |
| Inspect old committed backup files | `arise clean journals` |
| Review new orphans from the last recorded world update | `arise --pretend depclean --since-last-update` |
| Preview restoring a cleanup and its world entries | `arise --pretend recover undo-cleanup PATH` |
| Check which packages still need a slot | `arise why --keep dev-lang/python:3.12` |
| Rank orphans and protected retired slots by size | `arise audit cleanup` |
| Check for missing installed dependency declarations | `arise audit dependencies` |
| Check shared libraries without running installed programs | `arise doctor linkage` |
| Check for an interrupted transaction | `arise recover status` |

Cleanup requires approval of an exact preview and saves a signed recovery set before removal.

Put global options before the command. Use `--ask` to confirm an install.
Without `--ask` or `--pretend`, Arise can apply a verified plan immediately.
Use `--json` before a command for [machine-readable results](docs/json.md).

If Python or emerge fails, start with `arise doctor rescue`. For an installation
mounted under a live system, run the check from the working environment.

```sh
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise doctor rescue
```

For a [Gentoo Prefix](COMPATIBILITY.md#gentoo-prefix) inside a mounted root,
set both `ROOT` and `EPREFIX`. Follow the [recovery guide](docs/rescue.md)
before changing packages.
For more examples, use `arise help install`, `man arise`, `info arise`,
or the [documentation index](docs/README.md).

### Sync an overlay from an archive

For an overlay that publishes ZIP snapshots, add an entry like this to
`/etc/portage/repos.conf/example.conf`. Match the section name to the
archive’s `profiles/repo_name` and use a dedicated, empty location.

```ini
[example]
location = /var/db/repos/example
sync-type = zipfile
sync-uri = https://example.org/overlay.zip
```

Run `arise sync example`. Arise shares Portage’s ZIP update marker and
checks the new tree before replacing the old one. Keep local edits elsewhere.
For a direct tar URL, use `sync-type = tarball` in Arise.

If the publisher signs the archive, add these settings to the same section.
Obtain the public key independently and keep it outside the repository.

```ini
sync-archive-verify-signature = yes
sync-openpgp-key-path = /etc/portage/keys/example.asc
sync-archive-signature-uri = https://example.org/overlay.zip.sig
```

Arise checks the detached OpenPGP signature before extraction. Omit the
signature URI for the default `.asc` suffix. Direct downloads without these
settings are unsigned. Use Arise for each sync when relying on this policy.

### Bootstrap Gentoo from a signed daily snapshot

With the Gentoo release public key installed, configure the following in
`repos.conf` and run `arise sync gentoo`. Start with an empty location or
an existing webrsync tree. Keep an existing Git checkout separate.

```ini
[gentoo]
location = /var/db/repos/gentoo
sync-type = webrsync
sync-webrsync-verify-signature = yes
sync-openpgp-key-path = /usr/share/openpgp-keys/gentoo-release.asc
```

Arise checks `DISTDIR` and then `GENTOO_MIRRORS`. It verifies the checksum,
signature, repository name, and timestamp before replacing the tree.
Set `sync-webrsync-keep-snapshots = yes` to save the signed files for reuse.
The bzip2 path works without Python, GnuPG, rsync, or xz.

## Troubleshoot a fresh installation

```sh
ROOT=/mnt/gentoo arise doctor network
arise --json doctor graphics
arise doctor session --tui
arise rescue bootstrap-plan @world
```

The OS checks need no resolver index. Use an unprefixed ROOT for static
configuration. Run session checks from the affected login for live evidence.
The read-only bootstrap preview needs an indexed repository and installed
database. For a build cycle it tries disabling one enabled build conditional
on a new package. It shows a temporary rule only after validating both
the first build and the projected world update that restores the flag.
Always preview again against the actual installation after each change.

## Correctness and performance

Arise validates a proposed package plan against an independently constructed
final state before execution. Commits run one at a time and use a journal
for recovery.

With `--jobs=2`, independent new installs without package hooks can build
in parallel. Arise stages them as temporary zstd-compressed binary packages
and installs each in turn. Use `--jobs=1` (the default) to avoid the extra
disk space. Let Arise finish before starting emerge on the same system.

Arise checks that workers wait for dependencies before starting a package.
Reusing the dependency graph cut median ordering and validation time from
5.74 ms to 3.42 ms in a [synthetic 512-action plan](docs/performance-results.md#ordering-package-actions).

On a [1,293-package workstation](docs/performance-results.md#checking-a-damaged-workstation),
the development build cut the median time to preview 11 removals from
1,193 to 547 ms. Median peak memory fell from 373 to 44 MiB.

Arise orders upgrades to keep runtime providers available during removal
hooks. If a cycle forces an early replacement, the default policy warns
you. Use [`--strictness=pms`](docs/configuration-layout.md#plan-strictness)
to reject that plan.
Ordering a [synthetic chain of 2,048 removals](docs/performance-results.md#ordering-removals)
took a median of 9.24 ms with the installed graph in memory.

[Inspecting a package](docs/performance-results.md#inspecting-a-package)
took 167–182 ms on a system with 1,293 installed records, down from
2.27–2.35 seconds. Three queries returned byte-identical JSON, with
median peak memory below 46 MiB each.

[Looking up installed USE flags](docs/performance-results.md#explaining-use-flags)
took 12 ms with Arise and 330 ms with equery. All 14 declared flags agreed
on installed state and description. Equery also calculates proposed settings.

Checking other owners before removal took a median of 26.4 ms, down from
140.8 ms on a [synthetic 100,000-entry inventory](docs/performance-results.md#checking-file-ownership).

Streaming a 64 MiB sparse image into a binary package cut total Go
allocations from 188 MB to 20.4 MB per archive in the
[package creation benchmark](docs/performance-results.md#creating-a-binary-package).

On a [41-package conflict test](docs/performance-results.md#equivalent-pretend-plans-and-searches),
Arise took **24 ms**, pkgcore 287 ms, and emerge 1,973 ms to plan the same
versions. The [workstation world test](docs/performance-results.md#planning-a-world-update)
now verifies 119 actions in the development build and defers 13. Faster
index reads reduced the median for that preview from 2.107 s to 1.766 s.

On a separate six-repository test, a warm index refresh fell from
22.34 s to 7.02 s across 37,636 entries. The new index caught 21 stale
records and matched Portage’s fresh evaluation of all 21.
See the [performance results](docs/performance-results.md) for test conditions,
search comparisons, compiler scheduling, and recovery checks.

## Contributing

When changing command output, follow the [diagnostic standard](docs/development.md#diagnostic-standard).
See the [development guide](docs/development.md) for `make build`,
`make static`, and tests, or browse the [roadmap](ROADMAP.md) and [open work](PUNCHLIST.md).

GPL-3.0. See [LICENSE](LICENSE).
