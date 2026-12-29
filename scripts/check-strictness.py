#!/usr/bin/env python3
"""Check ordering, approvals, and legacy resume behavior in a disposable root."""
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

    def recipe(name, version, extra=""):
        path = root / "var/db/repos/gentoo/app-misc" / name / f"{name}-{version}.ebuild"
        lab["write"](path, lab["EBUILD"] + extra + "\n")

    recipe("alpha", 1, 'RDEPEND="|| ( !!=app-misc/alpha-2 app-misc/absent )"')
    recipe("bravo", 1, '''RDEPEND="=app-misc/charlie-1"
pkg_prerm() { has_version =app-misc/charlie-1 || die "lost old provider"; }''')
    recipe("delta", 1, 'RDEPEND="app-misc/echo"')
    recipe("echo", 1, 'RDEPEND="app-misc/delta"')
    arise("index")
    arise("install", "app-misc/alpha", "app-misc/bravo")

    # Same actions, different approval policy. A changed flag must stop
    # execution before any package files are removed.
    digests = {}
    repairs = {}
    for mode in ("portage", "pms"):
        flag = "--strictness=" + mode
        preview = json.loads(arise(flag, "--pretend", "--json", "uninstall", "app-misc/alpha"))
        if preview["options"].get("strictness", "pms") != mode:
            raise RuntimeError(preview)
        digests[mode] = preview["plan_sha256"]
        repair = json.loads(run(["/arise", flag, "--pretend", "--json", "rescue", "apply", "app-misc/alpha"], 0))
        if flag not in repair["options"] or not repair["complete"]:
            raise RuntimeError(repair)
        repairs[mode] = repair["plan_sha256"]
        # Only the circular runtime dependency is eligible for deferral.
        for command in (["--pretend"], ["solve"], ["rescue", "plan"]):
            output = arise(flag, *command, "app-misc/delta", status=int(mode == "pms"))
            if mode == "pms" and "phase order:" not in output:
                raise RuntimeError(output)
    if repairs["pms"] == repairs["portage"]:
        raise RuntimeError("rescue approval omitted strictness")
    if digests["pms"] == digests["portage"]:
        raise RuntimeError("uninstall approval omitted strictness")
    mismatch = arise("--approve-plan-sha256", digests["pms"], "uninstall", "app-misc/alpha", status=1)
    if "does not match current verified plan" not in mismatch:
        raise RuntimeError(mismatch)

    saved = {"packages": [{"cpv": "app-misc/delta-1", "atom": "app-misc/delta-1", "completed": False}]}
    (root / "old").write_text(json.dumps(saved))
    args = ["--pretend", "--resume", "--resume-file", "/old"]
    # The runner combines stderr diagnostics with the JSON on stdout.
    resume, _ = json.JSONDecoder().raw_decode(arise("--json", *args, status=1))
    if resume["options"].get("strictness", "pms") != "pms" or not resume["conflicts"]:
        raise RuntimeError(resume)
    if "--strictness conflicts" not in arise("--strictness=portage", *args, status=1):
        raise RuntimeError("legacy resume allowed a policy override")

    recipe("alpha", 2, 'pkg_preinst() { has_version =app-misc/alpha-1 && die "blocked predecessor"; :; }')
    recipe("bravo", 2, 'RDEPEND="=app-misc/charlie-2"')
    recipe("charlie", 2)
    arise("index")
    pair = ["app-misc/bravo", "app-misc/charlie"]
    for mode, targets in (("portage", ["app-misc/alpha"]), ("pms", ["app-misc/alpha"]), ("pms", pair)):
        for flags in (["--strictness=" + mode, "--pretend"], ["--strictness=" + mode]):
            output = arise(*flags, "--update", *targets, status=1)
            if "phase order:" not in output or "package transaction failed" in output:
                raise RuntimeError(output)
    for name in ("alpha", "bravo", "charlie"):
        vdb = root / "var/db/pkg/app-misc"
        if not (vdb / f"{name}-1/CONTENTS").exists() or (vdb / f"{name}-2").exists():
            raise RuntimeError(f"unsafe replacement attempted for {name}")
    # The default follows emerge: warn first, replace the provider, and finish
    # the upgrade even though the old package's removal hook then fails.
    warning = "removal hooks of app-misc/bravo-1 may need =app-misc/charlie-1. This plan installs app-misc/charlie-2 first."
    exact = ["=app-misc/bravo-2", "=app-misc/charlie-2"]
    for command in (["solve"], ["rescue", "plan"], ["--pretend", "rescue", "apply"]):
        text = run(["/arise", *command, *exact], 0)
        document = json.loads(run(["/arise", "--json", *command, *exact], 0))
        if command == ["solve"]:
            document = document["solutions"][0]["plan"]
        warnings = document["stages"][0].get("warnings", [])
        if warning not in text or warnings.count("The " + warning) != 1:
            raise RuntimeError((text, warnings))
    footer = "Preview complete. No packages were changed."
    if footer in arise("--quiet", "--pretend", "--update", *pair):
        raise RuntimeError("quiet preview printed the footer")
    preview = json.loads(arise("--json", "--pretend", "--update", *pair))
    if not preview["complete"] or preview["warnings"].count("The " + warning) != 1:
        raise RuntimeError(preview)
    for flags in (["--pretend"], []):
        output = arise(*flags, "--update", *pair)
        if warning not in output or not flags and "lost old provider" not in output:
            raise RuntimeError(output)
        if output.rstrip().endswith(footer) != bool(flags):
            raise RuntimeError(output)
    for name in ("bravo", "charlie"):
        if (vdb / f"{name}-1").exists() or not (vdb / f"{name}-2/CONTENTS").exists():
            raise RuntimeError(f"incomplete default upgrade of {name}")
    # A circular RDEPEND can be deferred without sacrificing a hook.
    # Sort the provider first to exercise the old scheduler tie-break.
    recipe("apple", 1)
    recipe("berry", 1, 'RDEPEND="=app-misc/apple-1"\npkg_prerm() { has_version =app-misc/apple-1 || die "lost apple"; }')
    arise("index")
    arise("install", "app-misc/berry")
    recipe("apple", 2, 'RDEPEND="=app-misc/berry-2"')
    recipe("berry", 2, 'RDEPEND="=app-misc/apple-2"')
    arise("index")
    output = arise("-u", "=app-misc/apple-2", "=app-misc/berry-2")
    if "lost apple" in output or "removal hooks of app-misc/berry" in output:
        raise RuntimeError(output)
    print("Verified strictness across install, solve, rescue, uninstall, and legacy resume")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="arise-strictness-") as path:
        check(Path(path), Path(sys.argv[1]).resolve(strict=True))
