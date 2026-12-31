"""Guest-only check of independent Git rescue previews across a reboot per install."""
import json
from pathlib import Path
import subprocess
import sys

lab = Path("/lab")
root = lab / "target"
repo = root / "var/db/repos/gentoo"
world = root / "var/lib/portage/world"
payload = root / "opt/git-rescue/version"


def run(*args):
    return subprocess.check_output(["chroot", root, "/arise", *args], text=True, timeout=60)


def installed(version):
    if version == 5 and (payload.parent / "built-with").read_text().strip() != "4":
        raise RuntimeError("Version 5 did not build with the installed version 4 payload")
    records = sorted(p.name for p in (root / "var/db/pkg/app-misc").glob("tool-*"))
    if (records != [f"tool-{version}"] or payload.read_text().strip() != str(version)
            or world.read_text().strip() != "app-admin/ledger"):
        raise RuntimeError("Wrong package record, payload, or world selection")


def install(version):
    # Only use fixture trees and exact targets prepared outside the VM.
    # Never execute a command or checkout path from the preview.
    tree = lab / str(version)
    if version != 5:
        repo.rename(lab / "head")
        tree.rename(repo)
    try:
        run("index")
        target = f"=app-misc/tool-{version}::gentoo"
        args = ["--oneshot", "install", target]
        plan = f"/step-{version}.json"
        run("--pretend", "--save-plan", plan, *args)
        run("--approve-plan", plan, *args)
        installed(version)
        print("LAB installed", version, flush=True)
    finally:
        if version != 5:
            repo.rename(tree)
            (lab / "head").rename(repo)


def check(phase):
    if ("arise_lab=1" not in Path("/proc/cmdline").read_text().split()
            or phase not in (5, 6, 7) or not (root / ".arise-rehearsal").is_file()):
        raise RuntimeError("Expected the isolated upgrade guest")
    if phase == 5:
        repo.rename(lab / "ledger")
        (lab / "head").rename(repo)
        install(1)
    before = 1 if phase == 5 else phase - 3
    installed(before)
    pins = json.loads((lab / "pins.json").read_text())
    report = json.loads(run("--json", "rescue", "history", "--effort", "exhaustive", "=app-misc/tool-5::gentoo"))
    expected = [(f"=app-misc/tool-{v}::gentoo", pins[str(v)]) for v in range(phase - 2, 6)]
    if [(s["target"], s["inputs"]["commit"]) for s in report["stages"]] != expected:
        raise RuntimeError(report)
    print("LAB reviewed", expected, flush=True)
    print("LAB attempts", report["attempts"], flush=True)
    installed(before)
    install(phase - 2)
    run("doctor", "vdb")
    ledger = subprocess.check_output(["chroot", root, "/opt/ledger"], text=True, timeout=10)
    config = (root / "etc/ledger.conf").read_text().splitlines()
    if ledger.strip() != "6 audit+trace preserved local" or "rotation=7" not in config:
        raise RuntimeError("Ledger flags, state, or configuration changed during the bridge")
    if phase == 7:
        repo.rename(lab / "head")
        (lab / "ledger").rename(repo)
        run("index")
        for _ in range(2):
            plan = json.loads(run("--json", "-puDN", "@world"))
            if not plan["complete"] or plan["actions"] or plan.get("uninstall") or plan.get("deferred_updates"):
                raise RuntimeError(plan)
    (root / "phase").write_text(f"{phase + 1}\n")
    print("LAB history verified", phase - 2)


if __name__ == "__main__":
    check(int(sys.argv[1]))
