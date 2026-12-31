#!/usr/bin/env python3
"""Rehearse upgrades through a move, profile change, and skipped snapshots."""
import argparse
import fcntl
import json
from pathlib import Path
import runpy
import shutil
import subprocess
import tempfile

helpers = runpy.run_path(str(Path(__file__).with_name("check-parallel-resume.py")))
write = helpers["write"]

RECIPE = r'''EAPI=8
DESCRIPTION="Persistent ledger fixture"
HOMEPAGE="https://example.org"
LICENSE="MIT"
KEYWORDS="amd64"
SLOT="0"
IUSE="audit trace"
REQUIRED_USE="audit"
S="${WORKDIR}"
src_compile() {
	if [[ -e /hold ]]; then
		: > "${T}/ledger-ready" || die
		sleep 50 || die
	fi
}
src_install() {
	local flags=audit
	if use trace; then flags+=+trace; fi
	printf '#!/bin/bash\n. /etc/ledger.conf || exit 1\necho "%s %s $(</var/lib/ledger-state) $region"\n' "${PV}" "$flags" > ledger || die
	exeinto /opt
	doexe ledger
	echo region=default > ledger.conf || die
	if [[ ${PV} != 1 ]]; then echo rotation=7 >> ledger.conf || die; fi
	insinto /etc
	doins ledger.conf
}
'''


def prepare(root, *, host_config=True):
    helpers["prepare"](root, host_config=host_config)
    write(root / ".arise-rehearsal", "isolated\n")
    write(root / "phase", "1\n")
    shutil.copyfile(Path(__file__).with_name("long-lived-trial.sh"), root / "trial")
    repo = root / "var/db/repos/gentoo"
    (repo / "app-admin").mkdir()
    write(repo / "profiles/categories", "app-misc\napp-admin\n")
    write(repo / "profiles/current/eapi", "8\n")
    write(repo / "profiles/current/parent", "../local\n")
    write(repo / "profiles/current/make.defaults", 'USE="trace"\n')
    write(repo / "app-misc/ledger/ledger-1.ebuild", RECIPE)
    write(root / "snapshot2/updates/1Q-2026", "move app-misc/ledger app-admin/ledger\n")
    for version in (2, 6):
        write(root / f"snapshot{version}/ledger/ledger-{version}.ebuild", RECIPE)
    write(root / "etc/portage/package.use", "app-misc/ledger audit\n")
    with (root / "etc/portage/make.conf").open("a") as f:
        f.write('CONFIG_PROTECT="/etc"\n')
    write(root / "etc/dispatch-conf.conf",
          "archive-dir=/etc/config-archive\ndiff=diff -u %s %s\nreplace-cvs=no\nreplace-wscomments=no\nignore-previously-merged=yes\n")


def sandbox(root, binary):
    prepare(root)
    run = helpers["isolated_runner"](root, binary)
    for stage in range(1, 6):
        output = run(["/bin/bash", "-x", "/trial"], 0)
        if f"PASS snapshot step {stage}" not in output:
            raise RuntimeError(output)
        print(f"PASS snapshot step {stage}", flush=True)


def guest(base, args):
    disk = base / "disk"
    target = disk / "target"
    prepare(target)
    for path in ("usr", "bin", "sbin", "lib", "lib64", "dev", "proc", "sys"):
        (target / path).mkdir()
    for path in ("dev", "proc", "sys", "mnt", "tmp", "run"):
        (disk / path).mkdir()
    for path in ("bin", "lib64"):
        shutil.copytree(args.init_tools / path, disk / path, symlinks=True)
    shutil.copyfile(Path(__file__).with_name("long-lived-init.sh"), disk / "init")
    (disk / "init").chmod(0o700)
    shutil.copy(args.arise, target / "arise")
    image = base / "target.img"
    with image.open("xb") as f:
        f.truncate(3 << 30)
    subprocess.run(["mke2fs", "-t", "ext4", "-q", "-d", disk, image], check=True)
    config = {
        "boot-source": {"kernel_image_path": "/vmlinux", "boot_args":
                        "console=ttyS0 root=/dev/vda rw rootfstype=ext4 rootwait init=/init reboot=k panic=1 pci=off loglevel=4"},
        "machine-config": {"vcpu_count": 2, "mem_size_mib": 2048, "smt": False},
        "drives": [{"drive_id": "target", "path_on_host": "/target.img", "is_root_device": True,
                    "is_read_only": False},
                   {"drive_id": "tools", "path_on_host": "/tools.img", "is_root_device": False,
                    "is_read_only": True}],
    }
    write(base / "guest.json", json.dumps(config))
    cmd = ["bwrap", "--unshare-all", "--die-with-parent", "--new-session", "--clearenv", "--dev", "/dev",
           "--dev-bind", "/dev/kvm", "/dev/kvm", "--proc", "/proc",
           "--ro-bind", args.firecracker.resolve(), "/firecracker", "--ro-bind", args.kernel.resolve(), "/vmlinux",
           "--ro-bind", base / "guest.json", "/guest.json", "--ro-bind", args.tools_disk.resolve(), "/tools.img",
           "--bind", image, "/target.img", "/firecracker", "--no-api", "--config-file", "/guest.json"]
    boots = set()
    with args.tools_lock.open("rb") as lock:
        fcntl.flock(lock, fcntl.LOCK_SH | fcntl.LOCK_NB)
        for stage in range(1, 6):
            proc = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                                  stdin=subprocess.DEVNULL, timeout=180, text=True, errors="replace")
            lines = proc.stdout.splitlines()
            ids = [line.split()[-1] for line in lines if line.startswith("BOOT ")]
            if (proc.returncode or len(ids) != 1 or ids[0] in boots or "LAB exit 0" not in lines
                    or f"PASS snapshot step {stage}" not in lines or "LAB remount failed" in lines
                    or "EXT4-fs error" in proc.stdout or "Firecracker exiting successfully" not in proc.stdout):
                raise RuntimeError(proc.stdout[-3500:])
            boots.add(ids[0])
            print(f"PASS snapshot step {stage} on boot {ids[0]}", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("arise", type=Path)
    vm = ("firecracker", "kernel", "tools-disk", "tools-lock", "init-tools")
    for option in vm:
        parser.add_argument("--" + option, type=Path)
    args = parser.parse_args()
    provided = [getattr(args, option.replace("-", "_")) for option in vm]
    if any(provided) and not all(provided):
        parser.error("guest mode requires all five VM inputs")
    with tempfile.TemporaryDirectory(prefix="arise-upgrades-") as d:
        if args.firecracker:
            guest(Path(d), args)
        else:
            sandbox(Path(d), args.arise.resolve())


if __name__ == "__main__":
    main()
