# Inspecting profile inheritance

```sh
arise profile show
arise profile show --explain
arise profile show --json
arise --portage-config-root /path/to/etc/portage profile show --explain
```

`show` reads the selected `make.profile` and follows its parents, including
cross-repository parents resolved through the configured repositories. It prints
layers in evaluation order. A shared parent appears once for each path that
reaches it. With `--explain`, the report also shows
each layer's parent references relative to that layer. The selected layer is
marked `[selected]`. Paths below the displayed `Root` use relative names;
cross-repository paths outside that root remain absolute.

If the selected profile is deprecated, review the suggested replacement
and migration notes before switching. The optional JSON field
`deprecation` contains `replacement` and `message`. A deprecated parent
does not mark its children deprecated.

Use `arise search --system --versions` to see the versions covered by
the profile and `arise search --world --installed` to include installed
packages you explicitly selected.

Text output aligns variable names and values, package atoms and flags, and
sources and contributions in separate columns. Long values wrap under the
value column at the terminal width, or 100 columns for redirected output.
Individual tokens and long source paths are preserved without truncation.

Section headings and variable names use Arise's cyan palette, source locations
use blue, positive USE tokens use green, and negative tokens use red. Global
USE masks and package masks use red. Colors supplement the policy names and
token signs. Automatic colors respect terminal detection, `NO_COLOR`, `NOCOLOR`,
and `TERM=dumb`. Use the global color option to override automatic detection:

```sh
arise --color=y profile show --explain
arise --color=n profile show --explain
```

Redirected output is uncolored in automatic mode. JSON output is always
uncolored, including with `--color=y`.

The report covers these profile settings.

- Merged `make.defaults` assignments, including references to earlier values.
- `@system` entries from `packages` and legacy `package.provided` entries for profile EAPIs below 7.
- Global USE masks and forces, including stable-only policy.
- Profile `package.mask` and `package.unmask` entries.
- Ordered package USE defaults, masks, and forces, including stable-only rules.

`--explain` adds the contributions in evaluation order with their physical file
and line number. Earlier assignments, removals, and overrides remain visible.
Backslash continuations point to the first physical line. For example:

```text
  VARIABLE  VALUE
  CFLAGS    "-O2 -pipe"
    SOURCE                    CONTRIBUTION
    base/make.defaults:10     "-O1"
    desktop/make.defaults:4   "-O2 -pipe"
```

Negative USE tokens in merged defaults retain explicit disable requests.
Package USE sections contain ordered rules: the final flag state depends on a
package's version, slot, repository, stability, and IUSE. Use `arise inspect ATOM`
for package-specific effective USE and visibility on the configured system.

For EAPIs 7–9, `arise inspect` keeps candidates with failed `REQUIRED_USE`
checks in the report. The JSON visibility status is `required_use_masked`
when the selected flags fail the rule and `invalid_required_use` when the
expression is malformed or names an undeclared flag. If a keyword or package
mask takes precedence, look for `required-use` in the visibility evidence.
Use `arise --json inspect sys-libs/zlib` to see the report structure.

For example, if `arise profile show` and `arise inspect sys-libs/zlib`
disagree on `static-libs`, check `/etc/portage/profile/package.use.force`
and `/etc/portage/profile/package.use.mask`. Arise applies the administrator's
`profile` directory after the selected repository profile when resolving and
inspecting packages. It ignores a local `parent` file. The directory must be
a real directory under the selected configuration root.

`arise profile show` isolates the repository profile's contributions. It excludes `make.globals`,
local `make.conf` and package policy, the command environment, and package IUSE.
Repository-wide mask files are excluded unless their directory is itself a
layer of the selected profile. Profile `package.unmask` entries are shown
separately from `package.mask`; they are applied when visibility is evaluated.

Arise supports declarative assignments and does not execute shell hooks or
scripts. Files outside the supported report, including `profile.bashrc`, are
listed under `unsupported_files`. Use `arise profile list` to check deprecation.

Each layer uses its own profile EAPI. In EAPIs 7–9, `package.mask` and USE
policy files may be directories. Arise reads their files in bytewise filename
order, ignoring hidden names and subdirectories. EAPI 9 also supports
`use.stable` and `package.use.stable`.

JSON output always includes provenance, with or without `--explain`. It uses
the [`arise.profile.v1` schema](schemas/profile-v1.schema.json), with defaults
sorted by variable name, layers, and contributions in evaluation order, and
empty lists represented as arrays. `scope` is always `profile`. Policy `kind`
distinguishes effective entries from `ordered_rules` requiring package context.

The command only reads configuration and does not need an Arise index or root
privileges. Exit status is 0 on success, 1 for inspection or output failure,
and 2 for invalid arguments. Missing profiles, parent cycles, invalid parent
paths, and unreadable policy fail the command without emitting a partial report.

## Finding comparison candidates

```sh
arise profile list
arise profile list --all
arise profile list --json
```

`list` reads the configured repositories' `profiles/profiles.desc` catalogs.
It filters entries by the active profile's `ARCH`, and shows the repository,
profile path, advertised status, selected marker, and leaf deprecation marker.
`--all` includes every advertised architecture. Status strings are retained as
published by each repository. This file format is defined by the
[Gentoo Package Manager Specification](https://projects.gentoo.org/pms/9/pms.html).

A catalog entry can point to a directory through a symbolic link within
the repository’s profiles directory. The selector keeps the advertised
name. Arise follows the link to compare it with the active directory, so
an alias can still appear as selected.
The target's full inheritance graph and policy are loaded when it is compared.
Check libc, ABI, init system, and filesystem layout before switching.
Malformed catalog entries or inaccessible advertised directories stop the
listing. Missing catalog files contribute no entries.

### When the active profile is broken

Use `--all` to list candidates even when `make.profile` is missing,
dangling, or unreadable. Arise reports the error and leaves every candidate
unselected. If the profile has no `ARCH`, `--all` also avoids guessing
the architecture. To compare two candidates, name both explicitly.

```sh
arise --portage-config-root /mnt/gentoo/etc/portage profile list --all
arise --portage-config-root /mnt/gentoo/etc/portage profile diff \
  gentoo:default/linux/amd64/23.0 gentoo:default/linux/amd64/23.0/systemd
```

These commands leave the selection untouched. Repository locations must
resolve on the host. Check the selectors against your own catalog.

JSON uses the [`arise.profile-catalog.v1` schema](schemas/profile-catalog-v1.schema.json).
When selection fails, `active_error` gives the reason, `active_path`, and
`architecture` are empty, and `all_architectures` is true.

## Comparing profiles

```sh
arise profile diff gentoo:default/linux/amd64/23.0/split-usr/desktop/plasma
arise profile diff --explain gentoo:default/linux/amd64/23.0/split-usr/desktop/plasma
arise profile diff --json gentoo:default/linux/amd64/23.0/split-usr/desktop/plasma
arise profile diff gentoo:default/linux/amd64/23.0 gentoo:default/linux/amd64/23.0/desktop
```

With one operand, `diff` compares the active profile with the target. With two,
it compares the explicit before and after profiles, even without an active
selection. Select profiles with `REPOSITORY:PROFILE`, an absolute directory
inside a configured repository, or a unique repository-relative path. The
reserved selector `active` means the current `make.profile`. Ambiguous relative
paths require repository qualification. Unlisted custom profiles inside configured
repositories can also be compared.

The text diff uses red `-` rows and green `+` rows for changed inheritance,
defaults, global USE policy, system packages, package visibility policy, and
package USE rules. Scalar values retain quotes, and `(unset)` distinguishes an
absent assignment from an empty string. Incremental variables show token
changes; order-sensitive expressions such as `ACCEPT_LICENSE` retain full values.
Set-valued policy ignores cosmetic ordering and duplicate entries;
package USE rules retain their order and duplicates. Unchanged rules at the
start and end of a changed block are omitted from text output, with counts.
`--explain` includes before and after source contributions for changed settings.
Source-only changes without value or rule changes are omitted.

JSON uses the [`arise.profile-diff.v1` schema](schemas/profile-diff-v1.schema.json).
It includes full before and after rule sequences and provenance for changed
settings, regardless of `--explain`. Both commands honor the global color and
configuration-root options. Exit status is 0 for a successful comparison,
including when differences exist, 1 for inspection/output failure, and 2 for
invalid arguments. Failures do not emit a partial report.

## Preview an update under another profile

Choose a selector from `arise profile list`. For example, on amd64 you can
check a split-usr desktop profile before deciding whether to switch.

```sh
candidate=gentoo:default/linux/amd64/23.0/split-usr/desktop
arise profile diff "$candidate"
arise profile why PYTHON_TARGETS "$candidate"
arise profile plan "$candidate"
arise --json profile plan "$candidate" >profile-plan.json
```

Use `diff` to see inherited repository defaults. Use `why VARIABLE` to trace
one global value from the active profile or supply a selector to inspect
another. Each profile assignment shows its source, expression, expansion,
and result. Check the final lines for local configuration and accepted
environment overrides. An empty string and an unset variable are distinct.
For package-specific USE decisions, check the package in the plan.

`plan` needs the resolver index. It runs two source previews of `@world`
with update, deep, new USE, and complete graph checks. Both use the same
installed graph, world selections, local configuration, and invocation
environment. Each uses its own profile policy and system set. Arise checks
both results independently and rejects a comparison if it detects changed
inputs. The active profile link stays untouched.

- **Added** means the candidate plan includes an extra action. **Dropped**
  means the candidate no longer needs that action. Only an explicit
  **unmerge** removes a package.
- **Changed** can include different USE flags or prerequisite edges. Cost
  differences stay unknown if either plan lacks size or timing data.
- **Blocked** names the side that failed. Arise withholds the comparison
  and exits 1. Resolve the cause and retry. Avoid applying a candidate's
  suggestions to the active system without reviewing their impact.

The dashboard offers the same checks. In `arise profile --tui`, press `p`
on a profile for its plan. Press Enter and then `w` on a changed variable
to compare global values and inspect either trace.

Only advertised profiles for the active architecture qualify for a plan.
Even a verified plan cannot establish migration safety. Read migration
news and check the toolchain, ABI, init system, and filesystem layout
before switching. In particular, a solver cannot move files for a merged
`/usr` transition.

### Machine-readable results

The [variable trace](schemas/profile-why-v1.schema.json) and
[plan comparison](schemas/profile-plan-v1.schema.json) support `--json`.
A blocked plan retains both outcomes with null `diff` and `delta`.
Use `actions_sha256` to compare ordered actions across runs. It excludes
timings and cannot authorize a transaction. These commands exit 0 on
success, 1 on inspection or resolution failure, and 2 for usage errors.
