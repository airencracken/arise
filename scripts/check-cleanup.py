#!/usr/bin/env python3
"""Check reviewed removal, interruption, and recovery in disposable Gentoo roots."""
import json
import os
from pathlib import Path
import runpy
import sys
import tempfile
import time

lab = runpy.run_path(str(Path(__file__).with_name("check-parallel-resume.py")))
write = lab["write"]
app, private, shared, other = lab["ATOMS"][:4]
remove = ["remove", "--with-deps", app]
approved = ["/arise", "--approve-plan", "/review.json"]
interrupt = r'''
/arise --approve-plan /review.json remove --with-deps app-misc/alpha &
worker=$!
for ((n=0;n<800;n++)); do
    if [[ -n $(find /var/tmp/arise -name arise-removing -print -quit) ]]; then
        kill -KILL "$worker" || exit 2
        wait "$worker"
        exit "$?"
    fi
    kill -0 "$worker" 2>/dev/null || break
    sleep .05
done
exit 3
'''


def check(root, binary, kill):
    lab["prepare"](root)
    repo = root / "var/db/repos/gentoo"
    world = root / "var/lib/portage/world"
    db = root / "var/db/pkg"
    write(repo / "profiles/local/packages", "*" + shared + "\n")
    write(repo / app / "alpha-1.ebuild", lab["EBUILD"] + f'\nRDEPEND="{private} {shared}"\n')
    if kill:
        write(repo / private / "bravo-1.ebuild", lab["EBUILD"] + r'''
pkg_postrm() {
    : > "$T/arise-removing" || die
    sleep 45
}
''')
    run = lab["isolated_runner"](root, binary)
    run(["/arise", "index"], 0)
    run(["/arise", "install", app, other], 0)
    run(["/arise", "deselect", other], 0)
    original = world.read_bytes()
    payload = root / "opt/arise-test/alpha.o"
    before = payload.read_bytes()
    for command in [["deselect", app], ["--deselect", app], ["select", other],
                    ["remove", app], ["unmerge", app], ["depclean"], ["recover", "rollback", "--all-active"]]:
        run(["/arise", "--preflight-only", *command], 2)
        assert world.read_bytes() == original and payload.read_bytes() == before
        assert (db / (app + "-1")).exists()
    if not kill:
        preview = ["depclean", "--after-deselect", app]
        args = ["/arise", "--pretend", "--json", *preview]
        original_plan = json.loads(run(args, 0))
        for fmt, header in [("dot", "digraph cleanup"), ("mermaid", "flowchart LR")]:
            graph = run(["/arise", "--pretend", "--graph=" + fmt, *preview], 0)
            assert graph.startswith(header) and graph == run(
                ["/arise", *preview, "--graph", fmt, "--pretend"], 0), graph
            assert all(name + "-1" in graph for name in (app, private, shared)), graph
            assert other + "-1" not in graph and graph.count("->") == 2, graph
            assert json.loads(run(args, 0)) == original_plan
            for flags in [[], ["--pretend", "--json"], ["--pretend", "--save-plan", "/unsafe"]]:
                run(["/arise", *flags, "--graph", fmt, *preview], 2)
        assert not (root / "unsafe").exists() and world.read_bytes() == original
    dep = db / (other + "-1") / "RDEPEND"
    write(dep, "app-misc/missing\n")
    run(["/arise", *remove], 1)
    for flag in ["--preflight-only", "--fetchonly", "--buildpkgonly", "--onlydeps"]:
        refusal = run(["/arise", flag, "uninstall", other], 2)
        assert "--pretend" in refusal and (db / (other + "-1")).exists(), refusal
    run(["/arise", "--pretend", "--save-plan", "/review.json", *remove], 0)
    plan = json.loads((root / "review.json").read_text())
    assert plan["complete"] and plan["targets"] == ["=" + p + "-1" for p in [app, private]], plan
    assert plan["dependency_findings_before"] == plan["dependency_findings_after"] > 0
    assert plan["impact"]["logical_bytes"] > 0
    if kill:
        out = run(["/bin/bash", "-c", interrupt], 137)
        assert world.read_text().strip() == app
    else:
        run([*approved, "depclean"], 1)
        run([*approved, "--preflight-only", *remove], 2)
        assert world.read_text().strip() == app and (db / (app + "-1")).exists()
        write(dep, private + "\n")
        run([*approved, *remove], 1)
        assert world.read_text().strip() == app and (db / (app + "-1")).exists()
        write(dep, "app-misc/missing\n")
        run(["/arise", "--pretend", "--save-plan", "/final.json", *remove], 0)
        out = run(["/arise", "--approve-plan", "/final.json", *remove], 0)
        assert not world.read_text().strip(), out
    packages = [app, private, shared, other]
    assert all((db / (p + "-1")).exists() == (p in [shared, other]) for p in packages)
    if kill:
        run(["/arise", "recover", "rollback", "--all-active"], 0)
        assert (db / (private + "-1")).exists()
    path, = [line.split()[-1] for line in out.splitlines()
             if line.startswith("Published complete pre-removal recovery set ")]
    if not kill:
        set_id = Path(path).name
        def pins():
            return json.loads(run(["/arise", "--json", "--pretend", "recover",
                                   "prune-sets", "configured"], 0))["results"][0]["pinned_sets"]
        run(["/arise", "recover", "pin-set", set_id, "--pretend"], 0)
        assert set_id not in pins()
        run(["/arise", "recover", "pin-set", set_id], 0)
        assert set_id in pins()
        run(["/arise", "recover", "unpin-set", set_id], 0)
        assert set_id not in pins()
    run(["/arise", "--pretend", "recover", "restore-set", path], 0)
    if not kill:
        write(world, "# edited after cleanup\n" + other)
    old = world.read_bytes()
    undo = ["recover", "undo-cleanup", path]
    preview = json.loads(run(["/arise", "--json", "--pretend", *undo], 0))
    assert preview["undo_cleanup"]["entries"] == [app] and world.read_bytes() == old
    run(["/arise", *undo], 0)
    assert world.read_text() == (app + "\n" if kill else "# edited after cleanup\n" + other + "\n" + app + "\n")
    assert payload.read_bytes() == before
    assert all((db / (p + "-1")).exists() for p in packages)
    print("Verified interrupted cleanup and recovery" if kill else
          "Verified scope, stale approval refusal, cleanup on a broken root, and restoration")


def check_journal_space(root, run):
    store = root / "var/tmp/arise/journal"
    commits = [p for p in store.glob("operation-*/state.json")
               if json.loads(p.read_text()).get("package_commit")]
    assert commits, "no durable package commits"
    for state in commits:
        assert not (state.parent / "entries.jsonl").exists(), state
        assert not (state.parent / "backups").exists(), state

    # A legacy package journal contains one regular-file preimage.
    legacy = store / "operation-1234567890123"
    legacy.mkdir(mode=0o700)
    payload = legacy / "backups/00000000"
    write(payload, "before" * 8192)
    state = legacy / "state.json"
    write(state, json.dumps(dict(version=5, root="/", live_root=True, status="committed",
                                 entries=[dict(path="opt/old", kind="file", backup="backups/00000000")])))
    stamp = time.time() - 30 * 86400
    for path in (payload, state):
        os.utime(path, (stamp, stamp))
    status = ["/arise", "--json", "recover", "status"]
    before = json.loads(run(status, 0))
    cmd = ["clean", "journals", "--keep", "1", "--older-than", "2w"]
    preview = json.loads(run(["/arise", "--json", "--pretend", *cmd, "--apply"], 0))
    report = preview["results"][0]
    assert report["preview"] and report["bytes"] == payload.stat().st_blocks * 512, report
    assert len(report["sections"][0]["items"]) == 1
    run(["/arise", *cmd, "--apply"], 0)
    assert not payload.exists() and json.loads(run(status, 0)) == before
    print("Verified automatic package cleanup, explicit legacy pruning, and preserved history")


def check_world(root, binary):
    lab["prepare"](root)
    repo = root / "var/db/repos/gentoo"
    write(repo / "profiles/local/packages", "*" + shared + "\n")
    write(repo / app / "alpha-1.ebuild", lab["EBUILD"] + f'\nRDEPEND="{private} {shared}"\n')
    run = lab["isolated_runner"](root, binary)
    run(["/arise", "index"], 0)
    run(["/arise", "install", app, other], 0)
    run(["/arise", "deselect", other], 0)
    write(repo / app / "alpha-2.ebuild", lab["EBUILD"] + f'\nRDEPEND="{shared}"\n')
    run(["/arise", "index"], 0)
    result = run(["/arise", "-uDN", "@world"], 0)
    assert "Newly orphaned packages 1." in result and "arise --pretend depclean =" + private + "-1" in result, result
    since = ["depclean", "--since-last-update"]
    run(["/arise", "--pretend", *since, other], 1)
    for args, name in [(["--since-last-update"], private), ([], other)]:
        command = ["depclean", *args]
        plan = json.loads(run(["/arise", "--json", "--pretend", *command], 0))
        assert plan["targets"] == ["=" + name + "-1"], plan
        if args:
            assert plan["scope"] == "since-last-update" and plan["world_update"]
            run(["/arise", "--approve-plan-sha256", plan["plan_sha256"], "depclean"], 1)
        run(["/arise", "--approve-plan-sha256", plan["plan_sha256"], *command], 0)
        again = json.loads(run(["/arise", "--pretend", "--json", *since], 0))
        assert again["targets"] == [] and not again["complete"], again
        assert not (root / "var/db/pkg" / (name + "-1")).exists()
        assert (root / "var/lib/portage/world").read_text().strip() == app
    check_journal_space(root, run)
    print("Verified world update, new orphan detection, targeted cleanup, and full cleanup")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as work:
        binary = Path(sys.argv[1]).resolve(strict=True)
        check(Path(work) / "normal", binary, False)
        check(Path(work) / "interrupted", binary, True)
        check_world(Path(work) / "world", binary)
