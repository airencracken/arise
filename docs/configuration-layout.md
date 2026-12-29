# Configuration and state ownership

Arise interoperates with Portage without claiming Portage's configuration
namespace.

## Current implementation

- `/etc/portage` is the implemented shared package-policy input.
- `/var/lib/arise/data` is the default indexed metadata database.
- Work trees, journals, resume state, and named plans default beneath
  `${PORTAGE_TMPDIR:-/var/tmp}/arise`; command-line flags can relocate each.
- `/var/log/emerge.log` is the default Portage-compatible merge-timing output.
- `/etc/arise/arise.conf` holds Arise preferences
  for the active Prefix. User preferences in `$XDG_CONFIG_HOME/arise/arise.conf`
  (normally `~/.config/arise/arise.conf`) take precedence per key. A mounted
  `ROOT` does not supply the operator's preferences.
- Arise writes native package logs and operation records beneath `/var/log/arise`.

## Inspect and set preferences

Run `arise config show` to see which file supplies each default. To
trace one setting, use `arise config show history.format`. For example,
this output points to line 2 of your user file.

```text
history.format = compact  (user /home/alex/.config/arise/arise.conf:2)
```

This check works without an installed package database. The separate
`arise config CATEGORY/PACKAGE` command runs a package's configuration hook.

Put the lines you want in `~/.config/arise/arise.conf` or the corresponding
XDG path. Use each key once. Keep angle brackets and omit shell quotes.
Lines starting with `#` are comments. Arise reads the file as data.
Use only trusted programs for the two interactive editor settings.

```ini
# One package per line
history.format = compact
history.incomplete.format = <date>  <status>  <atom>
history.stats.format = <package>  <median>  <total>
search.format = <category>/<name>

# Optional defaults for builds and terminal output
install.show-estimates = true
install.smart-jobs = true
resolver.strictness = portage
output.color = auto
output.progress = plain

# Interactive tools and repair planning
dispatch-conf.editor = vim -n
dispatch-conf.merge-tool = vimdiff -n -i NONE
rescue.effort = auto

# Cleanup retention
clean.older-than = 7d
clean.keep = 1
recovery.keep = 3
```

Use [history fields](history.md#choose-the-output) for the first three
keys. For search, try `arise search --format '<name>  <description>' vim`
before saving the pattern. A value of `default` restores a built-in layout
even if the system file sets a different one.

### Builds and output

Both install switches default to `false`. Enable `install.show-estimates`
for timing estimates from merge history. Enable `install.smart-jobs` to
prioritize ready builds within your job and resource limits. A resumed
transaction retains its recorded scheduling policy.

- `output.color` accepts `auto`, `y`, or `n`. Automatic mode detects the
  terminal. `NO_COLOR` and `NOCOLOR` take precedence over the file.
  An explicit `--color=y` still forces color for text.
- `output.progress` defaults to `auto`. Use `plain` for line-oriented logs
  without cursor movement, or `off` to suppress progress updates while
  keeping plans, warnings, and recovery messages.

### Plan strictness

`resolver.strictness` decides which phase-ordering rules can reject a plan.

- `portage` (default) first looks for a complete order. If a cycle
  prevents one, Arise can defer a circular `RDEPEND` in any supported
  EAPI. It tries to keep an installed provider or stage an alternative
  before running removal hooks. If the upgrade requires replacing a
  provider first, the plan names the old package and the replacement.
  Check these warnings in `arise solve`, `arise rescue plan`, or
  `arise --pretend rescue apply`. With `--json`, each affected stage
  has a `warnings` array.
- `pms` allows only EAPI 7 to defer a circular `RDEPEND` (PMS 8.1),
  and old packages keep their runtime providers through `pkg_prerm` and
  `pkg_postrm` (PMS 9.2).

Both modes protect removal hooks when a provider is unmerged or when the
plan does not fix the order of two replacements. Both reject missing build
dependencies, unresolved blockers, strong blocker overlap, and broken final
states. If a full rebuild in `pms` mode stops on
a replacement cycle, use `arise rescue cycles` to preview a separate staged
update before retrying `arise -pe @world`.

Choose a mode in any of these ways. The first one set
wins:

1. `--strictness=pms` for one command
2. `ARISE_STRICTNESS=pms` in the environment
3. `resolver.strictness = pms` in the user file, then the system file

Plan approval covers the setting, and a resumed transaction keeps the one it
started with. Plans saved before this setting existed used the `pms` rules.

### Editors and rescue

- Press `e` in dispatch-conf to run `dispatch-conf.editor` with one path.
  Press `v` to run `dispatch-conf.merge-tool` with local and incoming
  copies. Quote individual arguments containing spaces. Arise passes the
  arguments directly to the program. The value `default` inherits the
  existing `EDITOR`, `ARISE_MERGE_EDITOR`, and dispatch-conf settings.
  Manual merge (`m`) continues to use `merge` in `dispatch-conf.conf`.
- `rescue.effort` sets the [source repair search](rescue.md#choose-how-far-to-search)
  for guided rescue, plan, and apply. The built-in `auto` starts at normal
  and tries deep if needed. Choose `quick`, `normal`, `deep`, or `exhaustive`
  for a fixed budget. Binary plans, `solve`, and ordinary installs keep
  their own behavior.

- `clean.older-than` sets the minimum age for [cleanup](tool-equivalents.md#reclaim-disk-space).
  Use whole hours, days, or weeks. Builds and journals get at least 24 hours.
- `clean.keep` protects the newest N binary packages per package, slot,
  repository, and host tuple, N index copies per cache, and N committed
  journals for the selected root. Zero disables
  this extra protection. Neither setting authorizes deletion.

- `recovery.keep` sets how many recent verified, unpinned recovery sets to
  keep with `recover prune-sets configured`. The default is three. A numeric
  count overrides this preference. Pruning is always explicit. See
  [protect a rollback point](rescue.md#protect-a-rollback-point).

### Override a preference for one command

Command-line options take precedence over user settings, system settings,
and built-in defaults. Inspect a single setting with
`arise --json config show output.progress`.

```sh
arise history --format default firefox
arise search --format= firefox
arise --json search firefox
arise --pretend --progress=off --show-estimates=false --smart-jobs=false @world
arise dispatch-conf --editor vim --merge-tool 'vim -d'
arise rescue plan --effort quick @world
```

## Target ownership boundary

The maintained target layout is:

- `/etc/portage` is shared Gentoo package policy. Arise reads it for profiles,
  repositories, package policy, toolchain settings, and familiar emerge
  behavior. Arise must not write Arise-only keys or formats there.
- `/etc/arise` contains administrator-managed Arise configuration, including
  scheduler policy, plan-store defaults, remote builders, recovery backends,
  tinderbox endpoints, and presentation settings.
- `/var/lib/arise` contains durable machine state, operation metadata, resume
  state, attestations, and other data that is neither configuration nor cache.
- `/var/cache/arise` contains rebuildable indexes, resolver snapshots, remote
  metadata, and other disposable caches.
- `/var/log/arise` contains Arise-native logs. Portage-compatible merge timing
  records may additionally be emitted to Portage's established log location so
  tools such as genlop and qlop continue to work.
- `/run/arise` contains process-local locks and runtime coordination state.
- `/var/tmp/arise` contains build trees, prepared package images, and durable
  temporary transaction material that must survive an ordinary reboot policy.

Files emitted into a Portage-owned namespace must use a format and meaning that
Portage itself accepts. If Arise needs richer data, it stores the canonical form
in an Arise-owned namespace and emits a deliberately degraded, compatible view
for existing ecosystem tools.

Keep package policy in `/etc/portage` so Arise and Portage share the same
inputs. Preferences cannot approve plans, authorize repairs, or disable
verification.
