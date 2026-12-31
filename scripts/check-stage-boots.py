#!/usr/bin/env python3
"""Run the long-lived upgrade in a private workload root across seven full Gentoo boots."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import runpy
import shutil
import subprocess
import tempfile
import time

HERE = Path(__file__).resolve().parent
trial = runpy.run_path(str(HERE / "check-long-lived.py"))
write = trial["write"]


def digest(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha512").hexdigest()


def image(path, mib, tree=None):
    with path.open("xb") as f:
        f.truncate(mib << 20)
    populate = ["-d", tree] if tree else []
    subprocess.run(["mke2fs", "-t", "ext4", "-q", *populate, path], check=True)


def history(lab):
    # A backport of 2 after 3 makes the newest-first route one build longer.
    fixture = runpy.run_path(str(HERE / "check-git-rescue.py"))
    repo = lab / "head"
    shutil.copytree(lab / "target/var/db/repos/gentoo", repo)
    fixture["git"](repo, "init", "-q", "-b", "master")
    pins = {}
    previous = None
    for version in (1, 3, 2, 4, 5):
        pins[version] = fixture["commit"](repo, version, previous=previous,
                                          requires={4: ">=app-misc/tool-3", 5: "=app-misc/tool-4"}.get(version))
        previous = version
        if version in (1, 3, 4):
            shutil.copytree(repo, lab / str(version), ignore=shutil.ignore_patterns(".git"))
    write(lab / "pins.json", json.dumps(pins))
    shutil.copyfile(HERE / "stage-history.py", lab / "history.py")


def tools_tree(base):
    tree = base / "tools"
    for name in ("dev", "proc", "sys", "mnt", "bin"):
        (tree / name).mkdir(parents=True)
    for name in ("busybox", "tar", "xz"):
        binary = shutil.which(name)
        if not binary:
            raise RuntimeError(f"Missing host tool: {name}")
        shutil.copy(binary, tree / "bin" / name)
        libs = subprocess.check_output(["ldd", binary], text=True)
        for lib in re.findall(r"(?:^|\s)(/[^\s]+) \(", libs):
            dest = tree / lib[1:]
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy(lib, dest)
    (tree / "bin/sh").symlink_to("busybox")
    shutil.copyfile(HERE / "stage-init.sh", tree / "init")
    (tree / "init").chmod(0o700)
    return tree


def bootstrap(base, args):
    tree = tools_tree(base)
    shutil.copyfile(args.stage, tree / "stage.tar.xz")
    if digest(tree / "stage.tar.xz") != args.sha512:
        raise ValueError("Stage archive differs from the trusted SHA512")
    lab = tree / "lab"
    target = lab / "target"
    trial["prepare"](target, host_config=False)
    history(lab)
    if args.check_resolved:
        (lab / "check-resolved").touch()
    shutil.copy(args.arise, target / "arise")
    shutil.copyfile(HERE / "stage-service.sh", lab / "service")
    (lab / "service").chmod(0o700)
    write(lab / "layout", args.layout + "\n")
    image(base / "tools.img", 1024, tree)


def launch(base, args, stage, *, snapshot=None):
    preparing = stage == 0
    boot = "console=ttyS0 root=/dev/vda rw rootfstype=ext4 rootwait reboot=k panic=1 pci=off loglevel=4"
    if preparing:
        boot += " init=/init"
    else:
        # A serial login prompt can reset the terminal while the service writes evidence.
        boot += " arise_lab=1 systemd.getty_auto=no systemd.show_status=error"
    names = ["tools", "guest"] if preparing else ["guest"]
    if snapshot:
        names.append("snapshot")
    config = {
        "boot-source": {"kernel_image_path": "/vmlinux", "boot_args": boot},
        "machine-config": {"vcpu_count": 2, "mem_size_mib": 3072, "smt": False},
        "drives": [{"drive_id": n, "path_on_host": f"/{n}.img", "is_root_device": i == 0,
                    "is_read_only": n == "snapshot"} for i, n in enumerate(names)],
    }
    write(base / "config.json", json.dumps(config))
    cmd = ["bwrap", "--unshare-all", "--die-with-parent", "--new-session", "--clearenv",
           "--dev", "/dev", "--dev-bind", "/dev/kvm", "/dev/kvm", "--proc", "/proc",
           "--ro-bind", args.firecracker.resolve(), "/firecracker", "--ro-bind", args.kernel.resolve(), "/vmlinux",
           "--ro-bind", base / "config.json", "/config.json"]
    for name in names:
        if name == "snapshot":
            cmd.extend(["--ro-bind", snapshot.resolve(), "/snapshot.img"])
        else:
            cmd.extend(["--bind", base / f"{name}.img", f"/{name}.img"])
    log = args.output / f"boot-{stage}.log"
    started = int(time.time())
    with log.open("xb") as f:
        subprocess.run([*cmd, "/firecracker", "--no-api", "--config-file", "/config.json"],
                       stdout=f, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL, check=True, timeout=480 if snapshot else 180)
    output = log.read_text(errors="replace")
    if not preparing:
        check_clock(output, started, int(time.time()))
    return output


def check_clock(output, started, ended):
    times = re.findall(r"^LAB clock ([0-9]+)$", "\n".join(output.splitlines()), re.M)
    if (len(times) != 1 or not started - 2 <= int(times[0]) <= ended + 2
            or "Cannot access the Hardware Clock" in output or "hwclock failed" in output):
        raise RuntimeError(f"Guest clock outside boot window {started}..{ended} or RTC failure: {times}")


def verify(output, layout, stage, boots, *, check_resolved=False):
    lines = output.splitlines()
    if ("Firecracker exiting successfully" not in output or "EXT4-fs error" in output
            or "Kernel panic" in output or "LAB failed" in output):
        raise RuntimeError(output[-2500:])
    if stage == 0:
        if "LAB prepared" not in lines:
            raise RuntimeError(output[-2500:])
        return
    serial = "\n".join(lines)
    ids = re.findall(r"^LAB boot ([0-9a-f-]{36})$", serial, re.M)
    installs = [int(v) for v in re.findall(r"^LAB installed ([0-9]+)$", serial, re.M)]
    attempts = [int(v) for v in re.findall(r"^LAB attempts ([1-9][0-9]*)$", serial, re.M)]
    if (len(ids) != 1 or ids[0] in boots
            or (check_resolved and "LAB resolved ready" not in lines)
            or installs != {5: [1, 3], 6: [4], 7: [5]}.get(stage, [])
            or len(attempts) != (1 if stage >= 5 else 0)
            or (stage <= 5 and f"PASS snapshot step {stage}" not in lines)
            or (stage >= 2 and "LAB launchers verified" not in lines)
            or (stage >= 5 and f"LAB history verified {stage-2}" not in lines)
            or f"LAB passed {layout} {stage}" not in lines):
        raise RuntimeError(output[-2500:])
    boots.append(ids[0])
    return installs, attempts


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("arise", type=Path)
    for name in ("stage", "kernel", "firecracker", "output"):
        p.add_argument("--" + name, type=Path, required=True)
    p.add_argument("--layout", choices=("openrc-splitusr", "systemd"), required=True)
    p.add_argument("--sha512", required=True)
    p.add_argument("--keep", action="store_true", help="keep the verified final guest.img in the output directory")
    p.add_argument("--check-resolved", action="store_true",
                   help="require the systemd DNS stub and a local lookup on each boot")
    args = p.parse_args()
    if args.check_resolved and args.layout != "systemd":
        p.error("--check-resolved requires --layout systemd")
    args.output.mkdir(mode=0o700)
    with tempfile.TemporaryDirectory(dir=args.output) as temp:
        base = Path(temp).resolve()
        bootstrap(base, args)
        image(base / "guest.img", 6144)
        boots, installs, attempts = [], [], []
        for step in range(8):
            evidence = verify(launch(base, args, step), args.layout, step, boots,
                              check_resolved=args.check_resolved)
            if step:
                installs.extend(evidence[0])
                attempts.extend(evidence[1])
            print(f"PASS {args.layout} boot {step}", flush=True)
        subprocess.run(["e2fsck", "-fn", base / "guest.img"], check=True)
        if args.keep:
            (base / "guest.img").rename(args.output / "guest.img")
        pins = json.loads((base / "tools/lab/pins.json").read_text())
        result = dict(layout=args.layout, stage_sha512=args.sha512, kernel_sha512=digest(args.kernel),
                      arise_sha512=digest(base / "tools/lab/target/arise"), boot_ids=boots,
                      git_commits=pins, verified_installs=installs, history_attempts=attempts,
                      checked_resolved=args.check_resolved)
        write(args.output / "result.json", json.dumps(result, indent=2) + "\n")


if __name__ == "__main__":
    main()
