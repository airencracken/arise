# Standalone removal audit

A host installer can disappear between installation and a later unmerge.
Arise requires the tool during installation. It runs both removal hooks
even when the installer has since been unmerged.

## How we read §8.1

[PMS 8](https://projects.gentoo.org/pms/8/pms.html#x1-720008.1) and
[PMS 9](https://projects.gentoo.org/pms/9/pms.html#x1-740008.1) group
the four hooks under `RDEPEND` and `IDEPEND` in table 8.1. The paragraph
on `IDEPEND` specifically permits removal hooks to use these tools but
forbids assuming their availability. The [original PMS change](https://github.com/gentoo/pms/commit/11ffdd5a32b9bed132486efb939997b8749fbf9d)
introduced both statements together.

We apply the specific qualification to `pkg_prerm` and `pkg_postrm`.
An ebuild must tolerate absence, so a standalone removal can proceed
without reinstalling a tool needed only for installation. The table
still applies to `RDEPEND` and to both install hooks. This is Arise's
interpretation of the two REMOVE references. EAPI 7 has no `IDEPEND`.

## What the hooks observed

The [CLI regression](../../cmd/arise/removal_tool_test.go) installs
a host tool and a client in the same disposable root. Each removal has
a separate preview and approved plan. A preview must leave the trace
unchanged. Both removal hooks query the host database with `has_version -b`
and run the executable when present. The payload exists before removal
and is gone afterwards.

| Transaction | preinst | postinst | prerm | postrm |
| --- | --- | --- | --- | --- |
| Remove the client first | Called | Called | Called | Called |
| Unmerge the tool first | Called | Called | Absent | Absent |

All four cases passed in a disposable Gentoo guest as UID 0. Portage
3.0.82.2 and pkgcore 0.12.51 produced the same traces in eight actual
client removals. Arise installed its own fixtures. Both reference tools
removed Portage installations. The guest used a read-only base disk and
temporary writable roots. Agreement on these fixtures cannot settle the
wording on its own.

A test build that omitted `pkg_postrm` failed all four cases. A separate
Arise recovery test breaks the executable while keeping its record.
The hooks report failure, the CLI exits unsuccessfully and the removal
has committed. Check the recovery set before retrying.

## Replay

```sh
go test -count=1 -v ./cmd/arise -run '^Test(PMSRemovalTool|RemovalToolFailure)$'
go run github.com/airencracken/gentooling/cmd/pmsremove > removal.jsonl
python3 -B scripts/pms_review.py REMOVE --require-closed
```

To compare another manager, use a fresh disposable native root per row.
Install the exported `pms-tool` and `pms-client` ebuilds in that order.
When `remove_tool` is true, unmerge the tool in its own transaction.
Unmerge the client. Compare `var/tmp/pms-removal-trace` with the row
and check that the client record and payload were removed.
