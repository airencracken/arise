"""Run only inside a checked Gentoo stage clone. Approve just sys-apps/pv."""
import hashlib
import json
from pathlib import Path
import re
import shutil
import subprocess
import sys

arise = "/lab/target/arise"
world = Path("/var/lib/portage/world")
repo = Path("/var/db/repos/gentoo")
db = Path("/var/db/pkg/sys-apps")
versions = ("1.10.4", "1.12.7")


def run(*args):
    print("LAB run", *args, flush=True)
    result = subprocess.run(args, text=True, timeout=240, stdout=subprocess.PIPE)
    if result.returncode:
        print(result.stdout[-3000:], flush=True)
        result.check_returncode()
    return result.stdout


def check(version):
    if (sorted(p.name for p in db.glob("pv-*")) != ["pv-" + version]
            or world.read_text().splitlines() != ["sys-apps/pv"]
            or version not in run("pv", "--version").splitlines()[0]):
        raise RuntimeError("Unexpected installed package, binary, or world")
    with Path("data").open("rb") as f:
        out = subprocess.check_output(["pv", "-q"], stdin=f, timeout=10)
    if out != b"preserved across snapshots\n":
        raise RuntimeError("Changed payload")
    print("LAB verified", version, flush=True)


def preview(*args):
    output = run(arise, "--json", *args)
    plan = json.loads(output)
    if (plan["complete"] is not True or plan["resolution"]["verified"] is not True
            or plan["conflicts"] or plan.get("uninstall") or plan.get("deferred_updates") or plan.get("error")):
        raise RuntimeError(output[:2000])
    for action in plan["actions"]:
        if action["domain"] != "ROOT" or action["repository"] != "gentoo" or action["merge_type"] != "source":
            raise RuntimeError(action)
    return [a["cpv"] for a in plan["actions"]]


def emerge_preview(target):
    text = run("emerge", "--color=n", "-pvuDN", target)
    print(text, flush=True)
    packages = re.findall(r"^\[ebuild[^]]*\]\s+([^\s:]+)", text, re.M)
    total = re.search(r"^Total: (\d+) package", text, re.M)
    if not total or len(packages) != int(total.group(1)):
        raise RuntimeError("Incomplete emerge package list")
    return packages


def trial():
    if Path.cwd() != Path("/lab/snapshot") or "arise_lab=1" not in Path("/proc/cmdline").read_text().split():
        sys.exit("Not the snapshot guest")
    with open(arise, "rb") as binary:
        if hashlib.file_digest(binary, "sha512").hexdigest() != Path("arise.sha512").read_text():
            raise RuntimeError("Guest Arise binary differs from the requested build")
    phase = int(Path("phase").read_text())
    version = versions[0 if phase == 1 else 1]
    print("LAB snapshot", (repo / "metadata/timestamp.chk").read_text().strip(), flush=True)
    if phase == 1:
        if world.read_text().strip() or list(db.glob("pv-*")):
            raise RuntimeError("Expected an empty world with no pv")
        Path("data").write_bytes(b"preserved across snapshots\n")
        Path("/etc/portage/package.use/pv").write_text("sys-apps/pv ncurses\n")
    else:
        check(versions[phase - 2])
    if phase < 3:
        name = f"pv-{version}.tar.gz"
        shutil.copyfile(name, Path("/var/cache/distfiles") / name)
        print(run(arise, "index"), flush=True)
        args = ["install", "sys-apps/pv"] if phase == 1 else ["-uDN", "sys-apps/pv"]
        plan = f"/lab/snapshot/plan-{phase}.json"
        selected = preview("--pretend", "--save-plan", plan, *args)
        if selected != ["sys-apps/pv-" + version]:
            raise RuntimeError(selected)
        print(run(arise, "--approve-plan", plan, *args), flush=True)
        check(version)
    if Path("/etc/portage/package.use/pv").read_text() != "sys-apps/pv ncurses\n":
        raise RuntimeError("Changed local USE rule")
    if "ncurses" not in (db / f"pv-{version}/USE").read_text().split():
        raise RuntimeError("Lost ncurses USE flag")
    if preview("-puDN", "sys-apps/pv"):
        raise RuntimeError("Unexpected repeat installation")
    print(run("emerge", "--version").splitlines()[0], flush=True)
    if phase >= 2:
        actions = preview("-puDN", "@world")
        if actions != preview("-puDN", "@world"):
            raise RuntimeError("World plan changed without updates")
        print("LAB world", json.dumps(actions), flush=True)
    if phase == 3:
        packages = emerge_preview("@world")
        print("LAB emerge", json.dumps(packages), flush=True)
        if Path("/lab/layout").read_text().strip() == "openrc":
            # Exercise both IDEPEND sources even when the world plans agree.
            target = "app-crypt/pinentry"
            account = "acct-group/root"
            changed = json.loads(run(arise, "--json", "sets", "@changed-deps"))
            print("LAB pinentry", json.dumps({
                "arise": preview("-puDN", target),
                "emerge": emerge_preview(target),
                "explicit": preview("-puDN", "@world", "app-eselect/eselect-pinentry"),
                "account": preview("-puDN", account),
                "recorded_account": preview("-puDN", "--dynamic-deps=false", account),
                "changed_accounts": [x for x in changed["items"][0]["data"]["members"]
                                     if x.startswith("=acct-group/root-")],
            }), flush=True)
    Path("phase").write_text(str(phase + 1))


if __name__ == "__main__":
    trial()
