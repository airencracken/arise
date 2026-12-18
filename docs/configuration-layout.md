# Configuration and state ownership

Arise interoperates with Portage without claiming Portage's configuration
namespace.

## Current implementation

- `/etc/portage` is the implemented shared package-policy input.
- `/var/lib/arise/data` is the default indexed metadata database.
- Work trees, journals, resume state, and named plans default beneath
  `${PORTAGE_TMPDIR:-/var/tmp}/arise`; command-line flags can relocate each.
- `/var/log/emerge.log` is the default Portage-compatible merge-timing output.
- `/etc/arise/arise.conf` holds Arise display preferences
  for the active Prefix. User preferences in `$XDG_CONFIG_HOME/arise/arise.conf`
  (normally `~/.config/arise/arise.conf`) take precedence per key. A mounted
  `ROOT` does not supply the operator's preferences.
- Arise writes native package logs and operation records beneath `/var/log/arise`.

## Inspect and set display preferences

Run `arise config show` to see the effective value of each setting. To
trace one setting, use `arise config show history.format`. For example,
this output points to line 2 of your user file.

```text
history.format = compact  (user /home/alex/.config/arise/arise.conf:2)
```

This check works without an installed package database. The separate
`arise config CATEGORY/PACKAGE` command runs a package's configuration hook.

Put the lines you want in `~/.config/arise/arise.conf` or the corresponding
XDG path. Use each key once. Keep angle brackets and omit shell quotes.
Lines starting with `#` are comments. Arise never executes the file.

```ini
# One package per line
history.format = compact
history.incomplete.format = <date>  <status>  <atom>
history.stats.format = <package>  <median>  <total>
search.format = <category>/<name>
```

Use [history fields](history.md#choose-the-output) for the first three
keys. For search, try `arise search --format '<name>  <description>' vim`
before saving the pattern. A value of `default` restores a built-in layout
even if the system file sets a different one.

Explicit output options take precedence. These commands bypass saved formats
for one run.

```sh
arise history --format default firefox
arise search --format= firefox
arise --json search firefox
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

User preferences affect presentation only. Keep package policy in
`/etc/portage` so Arise and Portage share the same inputs.
