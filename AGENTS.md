# Arise

Make easy things trivial and hard things possible. When an operation
fails, explain what stopped it, identify the affected package or path,
and give the operator a safe next check.

- Start in `cmd/arise` for user-facing behavior. Keep CLI text, JSON,
  and optional TUI views backed by the same decision. Preserve existing
  JSON fields, exit statuses, and the ability to work without the TUI.
- Use `internal/resolve` for dependency selection. Keep independent plan
  validation independent. Test both when changing scheduling or conflicts.
- Track PMS requirements, Portage interoperability, and Arise recovery
  guarantees separately. For disagreements, record the EAPI, inputs, and
  expected result. A difference with emerge alone does not settle correctness.
- Use disposable roots for mutations. For transaction changes, test
  interruption, rollback, and retry. Keep the host VDB, world file, and
  journals out of fixtures. Check Prefix and mounted roots where relevant.
- Put reusable Gentoo semantics and portable fixtures in Gentooling.
  Keep Arise's repair decisions here.

## Testing standard

- Add or update tests for every behavior change. For a bug, reproduce it
  with a failing regression test before the fix when practical. Check that
  it fails for the reported reason, then rerun the same test after the fix.
- Test observable results and side effects. Derive expectations from an
  independent example, specification, or invariant. Include a success,
  a meaningful boundary, and a failure where relevant.
- Choose coverage by risk. Use focused unit tests for rules and integration
  tests at the boundaries they cross. For critical guards, try removing or
  inverting the guard in a disposable copy and confirm a test catches it.
  Preserve a minimal reproducer for any property or fuzz failure.
- Never weaken assertions, regenerate expectations blindly, or hide skipped
  or failing checks. Report commands run, passes, failures, blocked checks,
  and material gaps. For docs-only changes, validate affected examples,
  paths, and references. No new behavior tests are needed.

## Choose checks for the change

- **Resolution.** Use a small repository and installed database with an
  explicit expected plan. Exercise both resolver and validator. Feed the
  validator a hand-edited invalid order and verify rejection before any
  mutation. For cleanup, include a broken world and assert what stays.
- **Transactions.** Snapshot files, permissions, VDB, world, and journal
  state in a disposable root. Check preview and stale approval leave the
  target untouched. Inject failures around commit, reopen in a new process,
  and verify rollback or resume preserves committed work. Repeat recovery
  to catch double application. Use the race detector for shared state.
- **Interfaces.** Exercise the actual command route, exit code, stdout,
  and stderr. Decode JSON and check fields and types against the published
  contract. Check the human and TUI paths agree on blockers and actions.
- **Speed.** Compare the same repository snapshot, installed state, profile,
  flags, and cache conditions. Verify package choices and actions before
  comparing repeated timings. Report mismatches alongside measurements.

Start with focused tests, then run `make test vet` for code changes.
Choose `make test-tui`, `make test-race`, `make test-pms`, `make test-interop`,
or `make test-recovery` for the affected area. `make test-mutation` mutates
inputs and state. See `docs/testing/COVERAGE.md` for source mutation analysis.
Distinguish fixture results from live Gentoo comparisons.
