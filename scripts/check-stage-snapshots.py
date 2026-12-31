#!/usr/bin/env python3
"""Rehearse an offline source upgrade across two pinned, complete Gentoo trees."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
from pathlib import Path
import re
import runpy
import shutil
import subprocess
import tempfile

HERE = Path(__file__).resolve().parent
boots = runpy.run_path(str(HERE / "check-stage-boots.py"))
digest = boots["digest"]
COMMITS = ("3430e87f642e91da24f04d0ad39a332bc5cd14dd", "f5bbf96581b8564f45ee4420f5c5e1c199a9dd85")
DATES = ("Tue, 08 Sep 2026 17:46:02 +0000", "Wed, 30 Dec 2026 06:00:59 +0000")
VERSIONS = ("1.10.4", "1.12.7")
SEPTEMBER_STAGE = ("bd199be985f27edb140fe389db67efc7d25b45886a75619d42ecdc721cbb7a06"
                   "17d385723da006140f5c86b4e4d87221677b8c8dfc9d317e21d912cc51ac2268")


def check_source(path, manifest):
    rows = [line.split() for line in manifest.splitlines() if line.startswith("DIST " + path.name + " ")]
    if len(rows) != 1 or rows[0].count("SHA512") != 1 or rows[0][-1] == "SHA512":
        raise ValueError(f"Missing or ambiguous SHA512 for {path.name}")
    row = rows[0]
    if str(path.stat().st_size) != row[2] or digest(path) != row[row.index("SHA512") + 1]:
        raise ValueError(f"Source differs from Gentoo Manifest: {path.name}")


def prepare(base, args):
    for i, repo in enumerate((args.september_repo, args.december_repo)):
        with tempfile.TemporaryDirectory(dir=base) as tmp:
            tree = Path(tmp) / "gentoo"
            tree.mkdir()
            archive = Path(tmp) / "snapshot.tar"
            subprocess.run(["git", "--no-replace-objects", "-C", repo, "archive", "--format=tar",
                            "-o", archive, COMMITS[i]], check=True)
            subprocess.run(["tar", "--no-same-owner", "-xf", archive, "-C", tree], check=True)
            if (tree / "metadata/timestamp.chk").read_text().strip() != DATES[i]:
                raise ValueError("Unexpected repository date")
            name = f"pv-{VERSIONS[i]}.tar.gz"
            shutil.copyfile(args.distfiles / name, base / name)
            check_source(base / name, (tree / "sys-apps/pv/Manifest").read_text())
            disk = base / f"{i}.img"
            boots["image"](disk, 3072, tree)
            subprocess.run(["e2fsck", "-fn", disk], check=True)


def verify_install_tools(world, probe):
    # Set membership compares metadata. A normal deep update follows the
    # tools, without rebuilding either parent solely for a metadata change.
    tools = {"app-eselect/eselect-pinentry-0.7.5", "sys-apps/shadow-4.20.5"}
    parents = {"app-crypt/pinentry-1.3.3", "acct-group/root-0-r2"}
    for name, actions in (("world", world), ("pinentry", probe["arise"]), ("account", probe["account"])):
        if not tools.issubset(actions) or parents.intersection(actions):
            raise ValueError(f"Unexpected installer or parent selection for {name}")
    if probe["changed_accounts"] != ["=acct-group/root-0-r2"] or probe["recorded_account"] != []:
        raise ValueError("Expected an account recipe change absent from recorded dependencies")
    if sorted(world) != sorted(probe["explicit"]):
        raise ValueError("Explicit installer changed the world package list")


def verify(output, layout, phase):
    lines = output.splitlines()
    ids = re.findall(r"^LAB boot ([a-f0-9-]{36})$", "\n".join(lines), re.M)
    versions = [s.removeprefix("LAB verified ") for s in lines if s.startswith("LAB verified ")]
    expected = {1: [VERSIONS[0]], 2: list(VERSIONS), 3: [VERSIONS[1]]}
    if ("Firecracker exiting successfully" not in output or any(s in output for s in
            ("LAB failed", "Kernel panic", "EXT4-fs error")) or len(ids) != 1 or versions != expected[phase]
            or "LAB snapshot " + DATES[int(phase > 1)] not in lines
            or f"LAB passed {layout} {phase}" not in lines):
        raise RuntimeError(output[-2500:])
    report = dict(boot_id=ids[0], verified=versions)
    for key in ("world", "emerge"):
        if phase >= (2 if key == "world" else 3):
            prefix = f"LAB {key} "
            entries = [json.loads(line[len(prefix):]) for line in lines if line.startswith(prefix)]
            if len(entries) != 1 or not isinstance(entries[0], list) or not all(isinstance(x, str) for x in entries[0]):
                raise ValueError(f"Missing or ambiguous {key} plan")
            report[key] = entries[0]
    probes = [json.loads(line.removeprefix("LAB pinentry ")) for line in lines if line.startswith("LAB pinentry ")]
    if len(probes) != int(layout == "openrc" and phase == 3):
        raise ValueError("Missing or unexpected pinentry comparison")
    if probes:
        verify_install_tools(report["world"], probes[0])
        report["pinentry"] = probes[0]
    return report


def rehearse(inputs, args, guest):
    if guest:
        parent = json.loads((guest / "result.json").read_text())
        layout = parent["layout"]
        if layout not in ("systemd", "openrc-splitusr") or len(set(parent["boot_ids"])) != 7:
            raise ValueError("Expected a completed seven-boot lab")
        if parent["arise_sha512"] != digest(args.arise):
            raise ValueError("Use the same Arise executable as the guest")
    else:
        layout = "openrc"
        parent = dict(stage_sha512=SEPTEMBER_STAGE, boot_ids=[])
    args = argparse.Namespace(**vars(args))
    args.output = args.output / layout
    args.output.mkdir(mode=0o700)
    with tempfile.TemporaryDirectory(dir=args.output) as tmp:
        base = Path(tmp).resolve()
        tree = boots["tools_tree"](base)
        lab = tree / "lab"
        trial = lab / "snapshot"
        trial.mkdir(parents=True)
        (lab / "layout").write_text(layout + "\n")
        (trial / "phase").write_text("1\n")
        (trial / "arise.sha512").write_text(digest(args.arise))
        shutil.copyfile(HERE / "stage-snapshot.sh", lab / "service")
        (lab / "service").chmod(0o700)
        shutil.copyfile(HERE / "stage-snapshot.py", trial / "trial.py")
        for version in VERSIONS:
            name = f"pv-{version}.tar.gz"
            shutil.copyfile(inputs / name, trial / name)
        disk = base / "guest.img"
        if guest:
            subprocess.run(["cp", "--sparse=always", "--", guest / "guest.img", disk], check=True)
        else:
            shutil.copyfile(args.september_stage, tree / "stage.tar.xz")
            if digest(tree / "stage.tar.xz") != SEPTEMBER_STAGE:
                raise ValueError("Expected stage3-amd64-openrc-20260906T170102Z.tar.xz")
            (lab / "target").mkdir()
            (lab / "target/.arise-rehearsal").touch()
            shutil.copy(args.arise, lab / "target/arise")
            boots["image"](disk, 6144)
        boots["image"](base / "tools.img", 128 if guest else 1024, tree)
        boots["verify"](boots["launch"](base, args, 0), layout, 0, [])
        records = []
        ids = set(parent["boot_ids"])
        for phase in (1, 2, 3):
            snapshot = inputs / ("0.img" if phase == 1 else "1.img")
            output = boots["launch"](base, args, phase, snapshot=snapshot)
            record = verify(output, layout, phase)
            if record["boot_id"] in ids:
                raise RuntimeError("Replayed boot")
            ids.add(record["boot_id"])
            records.append(record)
            print("PASS", layout, phase, record["verified"], flush=True)
        if records[1]["world"] != records[2]["world"]:
            raise RuntimeError("World preview changed across reboot")
        subprocess.run(["e2fsck", "-fn", disk], check=True)
        if args.keep:
            disk.rename(args.output / "guest.img")
        arise, emerge = map(set, (records[-1]["world"], records[-1]["emerge"]))
        result = dict(layout=layout, stage_sha512=parent["stage_sha512"], arise_sha512=digest(args.arise),
                      kernel_sha512=digest(args.kernel), commits=COMMITS, boots=records,
                      only_arise=sorted(arise - emerge), only_emerge=sorted(emerge - arise))
        (args.output / "result.json").write_text(json.dumps(result, indent=2) + "\n")


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("arise", type=Path)
    for name in ("september-repo", "december-repo", "distfiles", "kernel", "firecracker", "output"):
        p.add_argument("--" + name, type=Path, required=True)
    p.add_argument("--guest", action="append", type=Path, default=[], help="seven-boot result directory with guest.img")
    p.add_argument("--september-stage", type=Path, help="verified September amd64 OpenRC stage archive")
    p.add_argument("--keep", action="store_true")
    args = p.parse_args()
    guests = args.guest + ([None] if args.september_stage else [])
    if not guests:
        p.error("specify --guest or --september-stage")
    args.output.mkdir(mode=0o700)
    with tempfile.TemporaryDirectory(dir=args.output) as tmp:
        inputs = Path(tmp).resolve()
        prepare(inputs, args)
        with ThreadPoolExecutor(max_workers=3) as pool:
            jobs = [pool.submit(rehearse, inputs, args, guest) for guest in guests]
            for job in jobs:
                job.result()


if __name__ == "__main__":
    main()
