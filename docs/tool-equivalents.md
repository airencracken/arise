# Find an Arise command

Use these commands with your existing Portage configuration and installed
database. Replace `ATOM` with a package such as `app-editors/vim`.
Check `arise COMMAND --help` for variants.

## Repair and package exports

| Task | Arise command |
|---|---|
| Inspect Python transitions without running Python | `arise python-cleaner --check` |
| Check interpreter startup on a trusted system | `arise python-cleaner --check --probe` |
| Review Perl transition repair modes | `arise help perl-cleaner` |
| Create a Portage-readable installed package | `arise quickpkg --gpkg ATOM` |
| Diagnose missing installed records | `arise doctor vdb` |

See [Python rescue and binary packages](rescue.md) before applying a repair.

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
