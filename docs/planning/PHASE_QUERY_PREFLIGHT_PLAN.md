# Phase queries

Arise collects version queries from the ebuild and its inherited eclasses.
For dynamic atoms, `has_version` and `best_version` call the read-only
`__phase-query` helper against the plan's ROOT, SYSROOT, or BROOT database.
Neither path needs Portage Python.

Arise opens its running executable before dropping privileges. Workers inherit
the descriptor, so the build user can run queries during a self-upgrade or from
a private launch directory. The build user still needs execute permission on
the binary. If the worker cannot execute it, the phase stops before an eclass
can mistake the failure for a missing package.

## Remaining work

- Classify current toolchain, Wine, Java, PHP, and CUDA queries. Add isolated
  fixtures for finite expansions and report static and runtime query counts.
- Check operators, slots, repositories, USE dependencies, arrays, loops, brace
  ranges, wrappers, nested inheritance, missing candidates, and malformed
  answers. Preserve repository precedence and keep the three roots distinct.
- Keep dynamic queries limited to validated atoms and approved roots. Never
  execute arbitrary commands or probe lifecycle phases to answer a query.
