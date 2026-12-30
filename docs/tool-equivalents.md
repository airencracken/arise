# Find an Arise command

Use these commands with your existing Portage configuration and installed
database. Replace `ATOM` with a package such as `app-editors/vim`.
Check `arise COMMAND --help` for variants.

## Repair and package exports

| Task | Arise command |
|---|---|
| Look up open Gentoo bugs online | `arise bugs ATOM` |
| Inspect Python transitions without running Python | `arise python-cleaner --check` |
| Check interpreter startup on a trusted system | `arise python-cleaner --check --probe` |
| Review Perl transition repair modes | `arise help perl-cleaner` |
| Create a Portage-readable installed package | `arise quickpkg --gpkg ATOM` |
| Diagnose missing installed records | `arise doctor vdb` |

See [Python rescue and binary packages](rescue.md) before applying a repair.

## Reclaim disk space

Run `arise clean all` to see estimated savings by category. Run as the
owner of the build directory for a complete inventory. Use `--quiet`
before `clean` for totals only. The default minimum age is seven days.

| Task | Preview |
| --- | --- |
| Check old downloads like `eclean-dist` | `arise clean distfiles` |
| Preview old binaries and retain two distinct versions | `arise clean binpkgs --keep-versions 2` |
| Preview one world removal and its unused dependencies | `arise --pretend remove --with-deps category/package` |
| Preview [old committed backups](rescue.md#reclaim-committed-journal-space) | `arise clean journals --keep 10` |
| Inspect tracked failed builds | `arise clean failed-builds` |
| Inspect abandoned tracked builds | `arise clean builds --older-than 24h` |
| Inspect your private read-only index copies | `arise clean cache` |
| Estimate space held by old commits in one Git mirror (development build) | `arise clean git` |

For installed packages, use the [reviewed cleanup workflow](rescue.md#preview-targeted-cleanup).
For cached files, review the paths before adding `--apply`. Each run checks the current state
again. `--pretend` always prevents removal, even with `--apply`.

```sh
arise clean distfiles --older-than 2w
arise clean distfiles --older-than 2w --apply
```

**Trimming a Git mirror is separate from `clean all`.** Use this only for a
dedicated Gentoo package checkout. Finish package jobs, syncs, and Git
operations first. Preview the current HEAD and estimated savings with
`arise clean git`. Use `--repo /path/to/checkout` before `clean` to select
another repository. Back up any history you need to keep.

`arise clean git --apply` keeps the current branch, HEAD, index, and files.
It discards older objects, reflogs, and saved fetch and reset references.
It neither syncs nor advances the branch. The branch must match its local
`origin` tracking ref. Arise refuses dirty or detached checkouts, extra refs
(including tags and stashes), shared objects, and linked worktrees.
It uses system Git to pack and check the retained snapshot before exchanging
Git metadata atomically. Allow space for a second pack on the same filesystem.
Repacking changes compression, so actual savings can differ from the preview.
[Search older history temporarily](stuck-updates.md#find-a-missing-intermediate-version)
with `arise rescue history --fetch` while the upstream still has the commits.

The default scan retains downloads listed in repository Manifests and
binary versions still in the tree. Arise also checks installed package
records and saved archive names, even if the ebuild changed without a
version bump. If a build never recorded those names, review old downloads
manually.
Keep a separate copy of irreplaceable files. Use the configured cache
directories only, and finish repository syncs and package operations first.

`--deep` also considers available, uninstalled versions. Arise keeps
downloads for installed package names and protects sources with restricted
fetching or unverified metadata. Avoid deep cleanup before offline work.
The newest binary per package, slot, repository, and host tuple stays by
default. Arise skips recovery sets and unreadable archives. It updates
matching package indexes together, preserving their compression. Supported
formats include plain text, gzip, bzip2, xz, zstd, LZ4, lzip, and lzop.
Keep the corresponding tools installed for external codecs. Signed,
inconsistent, or unknown companion indexes block binary cleanup and publication.

Build cleanup uses [Arise tracking records](rescue.md#reclaim-abandoned-build-space)
and leaves untracked directories alone. Cache cleanup only considers
complete copies owned by the current user. Active readers hold locks.
Publishing a new copy also trims an overflowing cache from more than
32 views toward 16. See [retention settings](configuration-layout.md).

## Installed state

| Reference operation | Native Arise operation |
| --- | --- |
| `portageq match` | `arise installed --match ATOM` |
| `portageq has_version` | `arise installed --has ATOM` |
| `portageq best_version` | `arise installed --best ATOM` |
| `portageq mass_best_version` | `arise installed --best ATOM...` |
| `portageq contents`, `qlist`, `equery files` | `arise installed --contents ATOM` |
| `portageq owners`, `qfile`, `equery belongs` | `arise installed --owner PATH...` |
| `equery uses`, `quse` | `arise --verbose installed --uses ATOM` |
| `euse -i -g FLAG` | `arise info --use-desc gentoo FLAG` |
| Look up a package-specific USE description | `arise info --use-desc gentoo CATEGORY/PACKAGE:FLAG` |
| `qsize`, `equery size` | `arise installed --size ATOM` |
| `qcheck`, `equery check` | `arise installed --check ATOM` |

## History and timing

| Reference workflow | Native Arise operation |
| --- | --- |
| genlop/qlop package history | `arise history [package]` |
| genlop/qlop timing summaries | `arise history stats [package]` |
| genlop -c or qlop -r | [`arise history current`](history.md#check-a-running-merge) |
| How often did a merge this far along finish in 15 minutes? | [`arise history current --within 15m`](history.md#how-much-longer-could-this-take) |
| merge/removal/sync date filters | `arise history --kind KIND --since DATE --until DATE` |
| upgrade-time prediction | `arise --show-estimates -pvuDN @world` |
| active Arise upgrade progress | `arise --show-estimates -avuDN @world` |

See [history and timing](history.md) for compressed logs, JSON, incomplete
records, and estimate limits. These are workflow equivalents, not complete
option-for-option replacements; history does not infer active processes from
unfinished log entries.

## Repository and configuration state

| Reference operation | Native Arise operation |
| --- | --- |
| `portageq best_visible` | `arise query --best-visible [--type=ebuild\|binary\|installed] ATOM` |
| `portageq mass_best_visible` | `arise query --best-visible [--type=...] ATOM...` |
| `portageq all_best_visible` | `arise query --all-best-visible` |
| `portageq metadata` | `arise query --metadata=KEY,... [--type=ebuild\|binary\|installed] ATOM` |
| `portageq expand_virtual` | `arise query --expand-virtual ATOM` |
| `portageq pquery`, `eix`, `qsearch` | `arise search` and `arise query` |
| `portageq pquery --maintainer-email` | `arise search --search-maintainer EMAIL` |
| `portageq pquery --orphaned` | `arise search --search-orphaned` |
| `portageq get_repos` | `arise info --repositories` |
| `portageq get_repo_path` | `arise info --repo-path REPOSITORY...` |
| `portageq repositories_configuration` | `arise info --repository-config` |
| `portageq master_repositories` | `arise info --masters REPOSITORY...` |
| `portageq available_eclasses` | `arise info --eclasses REPOSITORY...` |
| `portageq eclass_path` | `arise info --eclass-path REPOSITORY ECLASS...` |
| `portageq license_path` | `arise info --license-path REPOSITORY LICENSE...` |
| `portageq envvar` and path queries | `arise info --value VARIABLE...` |
| `portageq distdir`, `pkgdir`, `portdir`, `portdir_overlay`, `vdb_path`, `gentoo_mirrors` | `arise info --value VARIABLE...` |
| `portageq colormap` | `arise info --colors` |
| `portageq config_protect` | `arise info --value CONFIG_PROTECT` |
| `portageq config_protect_mask` | `arise info --value CONFIG_PROTECT_MASK` |
| `portageq is_protected` | `arise info --is-protected PATH...` |
| `portageq filter_protected` | `arise info --filter-protected` |
| `portageq list_preserved_libs` | `arise info --preserved-libs` |
| `equery which` | `arise query --ebuild ATOM` |

For protection queries, use absolute paths under `EROOT`. Include the mount
point and Prefix. The filter reads one path per line. A mask of `/`
excludes every path in that installation. Arise reads the two protection
lists from the target's generated `/etc/profile.env` before applying profile
and user settings. Rules match exact paths and descendants, including paths
that have yet to be created.

```sh
ROOT=/mnt EPREFIX=/opt/gentoo arise info --is-protected /mnt/opt/gentoo/etc/hosts
```

To identify the newest indexed binary built with a required flag, quote
the atom so the shell leaves its brackets intact.

```sh
arise query --metadata=CPV,BUILD_ID,repository,USE,CHOST,PATH,SIZE --type=binary 'dev-lang/python[ssl]'
```

The command prints one value per key in order. Unrecorded fields produce
blank lines. An unsupported key returns status 2 without partial output.
Binary queries use recorded flags. Source queries apply IUSE defaults and
profile and package settings. An index match alone cannot establish that
the archive is present or installable.

`arise state json` and the JSON forms of search and resolution provide richer
machine-readable package state while canonical line output remains available
for pipelines.

Deprecated Portage aliases map to the same native operation. Portage's
`debug_signal`, `signal_interrupt`, and `uses_configroot` are implementation
hooks rather than package-state queries; Arise supplies its own cooperative
signal handling, diagnostic traps, and explicit `--portage-config-root`
boundary instead of exposing those names as commands.
