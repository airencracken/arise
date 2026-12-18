# Releases

[0.0.67](0.0.67.md) adds rollback previews, verified recovery archive reuse, and targeted rescue execution.

[0.0.66](0.0.66.md) adds system rescue plans, protected configuration recovery, and wider JSON support.

[0.0.65](0.0.65.md) adds LLVM target checks, safer recovery, and faster conflict and binary planning.

[0.0.64](0.0.64.md) speeds up search and dependency planning and fixes version selection and plan validation.

[0.0.63](0.0.63.md) fixes staging helper behavior for data files, manuals, documentation, permissions, ownership, and links.

[0.0.62](0.0.62.md) fixes recursive permissions, ownership options, and localized manual page installation.

[0.0.61](0.0.61.md) fixes ownership validation when a source rebuild selects a different version in the installed slot.

[0.0.60](0.0.60.md) preserves execution options in resume checkpoints.

[0.0.59](0.0.59.md) fixes the search upgrade marker for locally accepted testing versions.

[0.0.58](0.0.58.md) makes package failures actionable from preflight through resume.

[0.0.57](0.0.57.md) fixes interleaved terminal output during package transactions.

[0.0.56](0.0.56.md) speeds up broad searches and dependency planning.

[0.0.55](0.0.55.md) fixes skipped ebuild patches and rejects builds with failed
helpers or symlinks pointing into their temporary source tree.

[0.0.54](0.0.54.md) captures intentionally removed installed files without
blocking updates and makes execution errors explain the cause and next step.

[0.0.53](0.0.53.md) corrects profile library layouts and execution provenance,
adds multilib release checks, and advances the execution ABI to 7 for repairs.

[0.0.52](0.0.52.md) fixes thin-archive finalization, preserves regular-archive
symbols, and supplies the verbose helper used by Portage executable QA checks.

[0.0.51](0.0.51.md) revalidates unrelated concurrent installs and isolates
resume checkpoints between Arise transactions.

[0.0.50](0.0.50.md) corrects retained-package warnings after external updates
and adds the missing metadata refresh to the Portage bootstrap instructions.

[0.0.49](0.0.49.md) repairs the package shell-state contract, adds Portage
comparison and self-build release gates, and advances the execution ABI to 6.

[0.0.48](0.0.48.md) isolates install QA scripts so Bash completion helpers cannot
leak into saved package environments and break pre-install hooks.

[0.0.47](0.0.47.md) fixes phase-state persistence, the binutils source directory,
and installed lifecycle state, and advances the execution ABI to 5.

[0.0.46](0.0.46.md) fixes recovery capture after protected config updates have
been consumed and preserves the full text of execution errors.

[0.0.45](0.0.45.md) fixes recovery capture of installed filenames containing
spaces, including Intel and Raspberry Pi firmware records.

[0.0.44](0.0.44.md) fixes execution of planned blocker removals and adds
package history queries and dependency-aware time estimates.
It remains experimental and `~amd64`; the full fresh-stage3 acceptance run
remains deferred.

[0.0.43](0.0.43.md) adds profile inheritance and policy inspection, advertised
profile discovery, and configuration comparison, backed by Gentooling.
It remains experimental and `~amd64`; the full fresh-stage3 acceptance run
remains deferred.

[0.0.42](0.0.42.md) covers world-update correctness and latency, resume,
replacement/recovery, and remote binary planning.

Earlier version notes remain in this directory. They describe their original
release, not current compatibility. Use the [compatibility matrix](../compatibility/PORTAGE_COMPATIBILITY_MATRIX.md)
for current support and [open work](../../PUNCHLIST.md) for remaining scope.
