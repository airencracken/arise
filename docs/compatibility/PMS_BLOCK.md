# Block operator audit

[PMS 7 §8.2.6.2](https://projects.gentoo.org/pms/7/pms.html#x1-770008.2.6.2),
[PMS 8 §8.3.2](https://projects.gentoo.org/pms/8/pms.html#x1-810008.3.2) and
[PMS 9 §8.3.2](https://projects.gentoo.org/pms/9/pms.html#x1-830008.3.2)
cover six BLOCK references in the [review queue](pms-review.tsv).

A selected blocker excludes a matching package from the final system.
A weak block (`!`) exempts the declaring version itself and permits temporary
overlap if the blocked package leaves later. A strong block (`!!`) must
hold when the dependency is required. The PMS 7 exception for packages
provided solely through `PROVIDE` concerns older EAPIs outside this audit.

## Choosing a plan

With `cat/lib-1:0` installed, `!!<cat/lib-2` can be satisfied by upgrading
to `cat/lib-2:0`. Installing the newer `cat/lib-3:1` alone leaves the old
slot installed. Arise can now find the same-slot upgrade inside a `||`
group as well. It keeps a satisfied alternative ahead of an upgrade made
solely to clear a blocker. The PMS allows other safe choices. See the
[comparison with Portage and pkgcore](DIFFERENCES.md#runtime-blockers).

A direct request still respects matching system and world entries. An
unreadable world file prevents automatic blocker removal and `@world`
expansion. Unrelated rescue previews can continue.

The [solver tests](../../internal/planadapter/block_corpus_test.go) replay
44 scenarios from Gentooling's `go run ./cmd/pmsblock` export across
EAPIs 7–9. They check the chosen action and its timing, then remove the
ordering constraint from replacement plans. The independent validator
rejects the unsafe strong cases and accepts weak overlap.

## What happens on failure

The [execution tests](../../internal/executor/block_execution_test.go)
use four workers and disposable roots. A strong build blocker leaves before
`pkg_setup`. A weak one can remain through `src_install`. A successful
strong replacement commits before the requester starts.

If the replacement fails in `pkg_preinst`, the old files and installed
record remain, neither new package is installed, and both actions stay
pending. A separate removal committed before compilation can survive a
later build failure. [Check the plan and resume state](PMS.md#check-a-blocked-upgrade)
before retrying.

## Replay

```sh
go test -count=1 ./internal/planadapter ./internal/executor ./internal/resolve \
  -run 'TestPMS(BlockCorpus|BlockExecution|BlockPhases)|TestBlockUpgradePolicy'
python3 -B scripts/pms_review.py BLOCK --require-closed
```
