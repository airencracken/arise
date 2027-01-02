# Releases

[Arise 0.1.15](0.1.15.md) checks networking, graphics, and login sessions
and previews a temporary USE change for a build cycle.
[Download the release](https://github.com/airencracken/arise/releases/tag/v0.1.15)
or [install from the overlay](../../README.md#install).

[Arise 0.1.14](0.1.14.md) previews testing keywords for a package and
its dependencies together and prints a single command for review.

[Arise 0.1.13](0.1.13.md) checks install-time tools during deep
updates and tries shorter historical recovery paths first.

[Arise 0.1.12](0.1.12.md) adds mounted Prefix repair previews, approved
launcher and tool restoration, and stricter rebuild checks.

[Arise 0.1.11](0.1.11.md) compares conflict fixes, checks slot retirement,
and shows how package sets, profiles, overlays, and binary builds affect an update.

[Arise 0.1.10](0.1.10.md) adds an optional terminal dashboard, named drafts,
build cost comparisons, and storage cleanup.

[Arise 0.1.9](0.1.9.md) fixes file descriptor exhaustion during large kernel
merges and makes interrupted operations easier to find and recover.

[Arise 0.1.8](0.1.8.md) adds scoped dependency cleanup, signed cleanup undo,
archive sync, and more detailed upgrade previews.

[Arise 0.1.7](0.1.7.md) handles more rebuild cycles, warns when removal
hooks could lose a library, and adds a choice of ordering rules.

[Arise 0.1.6](0.1.6.md) fixes upgrade and downgrade markers in `arise sync`
for packages with a live `9999` ebuild.

[Arise 0.1.5](0.1.5.md) explains blocked updates, compares build costs,
and keeps version queries working from private rescue directories.

[Arise 0.1.4](0.1.4.md) speeds up the preserved-library summary and
removes a redundant prefix from package messages.

[Arise 0.1.3](0.1.3.md) previews disk cleanup, protects installed source
archives, and keeps compressed binary package indexes in sync.

[Arise 0.1.2](0.1.2.md) adds exact merge times, saved preferences,
and reminders to review updated init scripts before rebooting.

[Arise 0.1.1](0.1.1.md) improves interrupted upgrades, configuration
checks, and recovery from conflicting package replacements.

[Arise 0.1.0](0.1.0.md) covers EAPIs 7–9, guided rescue, and recovery
after interrupted upgrades.

Before a rollback, [check which binary can read your recovery set](../rescue.md#verify-a-recovery-set).
Keep the binary that wrote your journals.

[Earlier release notes in Git](https://github.com/airencracken/arise/tree/a12aca0fb283224fdefaf54555299e78e5b8f25f/docs/releases)
