# Recovery presentation

Prioritize active and failed operations; summarize successful history. Identify
package, phase, ROOT, last durable event and exact next command. Keep full IDs
copyable and expose details/paths only on request. Old journals render unknown
metadata without guessing. Versioned JSON remains complete and uncolored.

Add optional package/plan/stage/time metadata at durable boundaries, without
per-entry synchronization. Status must distinguish interruption from corruption;
one malformed historical record cannot hide another active operation. Report
unreadable records and lock ownership, and preserve failed-rollback evidence.

New merges and removals release disposable copies after commit and
successful finalization. [Explicit cleanup](../rescue.md#reclaim-committed-journal-space)
handles older committed backups by age and count. Keep failed and
incomplete operations protected. Consider a separate byte budget for
archived metadata after measuring the compact records on long-lived systems.

Acceptance: hundreds of historical entries cannot bury one active operation;
healthy status is concise. Test old schemas, process death, corrupt records,
pruning boundaries, redirected/no-color output and large history. Presentation
must add no per-entry durability work.
