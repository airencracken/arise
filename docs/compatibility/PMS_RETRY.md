# Interrupted upgrades

During an upgrade, the old package can run removal hooks while the new
package runs its install hooks. If Arise stops partway through, first
check whether a package manager is still running. Preserve the checkpoint
and run `arise recover status`. Check the installed version, files, and
build log before planning another transaction.

## Phase guarantees

Section 11.3 of [PMS 7](https://projects.gentoo.org/pms/7/pms.html#x1-11500011.3),
[PMS 8](https://projects.gentoo.org/pms/8/pms.html#x1-11500011.3), and
[PMS 9](https://projects.gentoo.org/pms/9/pms.html#x1-11700011.3)
restricts changes by other packages from `pkg_setup` through merge and
`pkg_postinst`. Non-default `pkg_*` functions run exclusively. Each
phase may run at most once per package during one build process.

The [upgrade tests](../../internal/integration/retry/retry_test.go)
install version 1, start version 2, and kill the executing process after
each of 12 phase boundaries in each EAPI. The ebuilds record their own
phase names. The trace includes `pkg_prerm` and `pkg_postrm` from
version 1. Each of the 36 cases checks the exact trace up to interruption,
the installed record and the payload after journal recovery.

At each stop, a second Arise writer must be excluded on the target,
build host, and sysroot. An unrelated root remains available. After exit
the locks must be available again. Avoid running emerge or other
independent writers on the same roots during an Arise transaction.
They do not share the full Arise phase lock.

A [separate check](../../internal/oplock/phases_test.go) keeps a duplicate
directory descriptor open across release, as can happen when another
thread starts a child process. Arise now explicitly unlocks the target
and build host before closing its descriptors. Install, shared build, and
hook tests each check exclusion while active and immediate availability
after release.

## What can run again

The PMS limits calls within a build. Arise also checks what happens
across separate processes.

- After `pkg_pretend` there is no checkpoint yet. Start a fresh request.
- At the tested boundaries from `pkg_setup` through `pkg_postrm`,
  recovery leaves version 1 installed. Resuming the pending action
  starts a fresh build. The trace must show one complete new sequence.
  External effects of an earlier hook can survive rollback.
- Previously, a crash after `pkg_postinst` could leave version 2
  installed and still eligible for replay. Arise now records
  `finalizing` in the checkpoint before committing the package journal.
  It clears that marker when it records the outcome. This costs one
  extra durable checkpoint write per checkpointed installation.

Nine additional recovery cases cover three situations per EAPI.
Killing Arise just before journal commit leaves version 1 after rollback.
Killing it just after commit leaves version 2 installed. In either case,
`--resume` refuses an unresolved marker because the checkpoint alone
cannot establish which hooks completed. Losing the checkpoint before
the marker can be written aborts the commit. Older checkpoints lack
this evidence, so inspect them carefully after an interruption.

## Reproduce

The Gentooling generator emits one JSON object per case with both
ebuilds, the phase sequence, and the stop point. The Go tests use the
same corpus in disposable roots.

```sh
go run github.com/airencracken/gentooling/cmd/pmsretry > retry.jsonl
go test -count=1 -timeout=180s ./internal/integration/retry
python3 -B scripts/pms_review.py RETRY --require-closed
```
