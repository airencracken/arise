#!/usr/bin/env python3
"""Rehearse a fresh build cycle, then verify both installs in an isolated root."""
import json
from pathlib import Path
import runpy
import sys
import tempfile

lab = runpy.run_path(str(Path(__file__).with_name("check-parallel-resume.py")))


def check(root, binary):
    lab["prepare"](root)
    run = lab["isolated_runner"](root, binary)

    def arise(*args, status=0):
        return run(["/arise", "--jobs=1", "--jobs-tmpdir-require-free-gb=0", *args], status)

    repo = root / "var/db/repos/gentoo/app-misc"
    world = root / "var/lib/portage/world"
    rule = root / "etc/portage/package.use/bootstrap"
    lab["write"](repo.parent / "profiles/local/packages", "*app-misc/charlie\n")
    lab["write"](world, "app-misc/alpha\n")
    lab["write"](repo / "alpha/alpha-1.ebuild", lab["EBUILD"] +
                 'IUSE="+docs"\nDEPEND="docs? ( app-misc/bravo )"\n')
    lab["write"](repo / "bravo/bravo-1.ebuild", lab["EBUILD"] +
                 'DEPEND="app-misc/alpha"\n')
    arise("index")
    arise("--oneshot", "app-misc/charlie")
    initial = arise("-puDN", "@world", status=1)
    if "phase order" not in initial:
        raise RuntimeError(initial)
    report = json.loads(arise("--json", "rescue", "bootstrap-plan", "@world"))
    if not report["verified"] or report["temporary_package_use"] != "=app-misc/alpha-1::gentoo -docs":
        raise RuntimeError(report)
    expected = [[a["cpv"] for a in s["actions"]] for s in report["stages"]]
    if expected != [["app-misc/alpha-1"], ["app-misc/bravo-1", "app-misc/alpha-1"]]:
        raise RuntimeError(expected)
    if rule.exists() or sorted(p.name for p in (root / "var/db/pkg/app-misc").iterdir()) != ["charlie-1"]:
        raise RuntimeError("preview wrote target state")
    lab["write"](rule, report["temporary_package_use"] + "\n")
    arise("--oneshot", "--complete-graph", *report["stages"][0]["targets"])
    flags = root / "var/db/pkg/app-misc/alpha-1/USE"
    if "docs" in flags.read_text().split():
        raise RuntimeError("temporary rule did not take effect")
    rule.unlink()
    arise("-uDN", "@world")
    if "docs" not in flags.read_text().split() or world.read_text() != "app-misc/alpha\n":
        raise RuntimeError("world selection or original USE lost")
    final = json.loads(arise("--json", "-puDN", "@world"))
    if not final["complete"] or final["actions"] or final.get("uninstall"):
        raise RuntimeError(final)
    print("Fresh build cycle resolved, original USE restored, no further world actions")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="arise-bootstrap-") as directory:
        check(Path(directory), Path(sys.argv[1]).resolve(strict=True))
