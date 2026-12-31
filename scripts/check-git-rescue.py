#!/usr/bin/env python3
"""Check a Git rescue preview, then independently build its pins in a disposable root."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import runpy
import subprocess
import tempfile

helpers = runpy.run_path(str(Path(__file__).with_name("check-parallel-resume.py")))
write = helpers["write"]
CP = "app-misc/tool"
INSTALL = r'''S="${WORKDIR}"
src_compile() {
	if [[ ${BDEPEND} == =* ]]; then
		local previous
		read -r previous < /opt/git-rescue/version || die "missing predecessor"
		[[ ${BDEPEND} == "=app-misc/tool-${previous}" ]] || die "wrong predecessor"
		echo "${previous}" > built-with || die
	fi
	echo "${PV}" > version || die
}
src_install() {
	insinto /opt/git-rescue
	doins version
	if [[ -f built-with ]]; then doins built-with; fi
}
'''


def git(repo, *args):
    env = dict(PATH=os.environ["PATH"], HOME=str(repo.parent), GIT_CONFIG_GLOBAL="/dev/null",
               GIT_CONFIG_NOSYSTEM="1", GIT_OPTIONAL_LOCKS="0",
               GIT_AUTHOR_DATE="2026-01-01T00:00:00Z", GIT_COMMITTER_DATE="2026-01-01T00:00:00Z")
    return subprocess.run(["git", "-c", "user.name=Fixture", "-c", "user.email=test@example.org",
                           *args], cwd=repo, env=env, check=True, text=True,
                          stdout=subprocess.PIPE, timeout=30).stdout.strip()


def commit(repo, version, *, previous=None, requires=None):
    if version > 1:
        previous = previous or version - 1
        (repo / CP / f"tool-{previous}.ebuild").unlink()
        (repo / "metadata/md5-cache" / f"{CP}-{previous}").unlink()
    fields = dict(DESCRIPTION="Git rescue fixture", LICENSE="MIT", KEYWORDS="amd64",
                  HOMEPAGE="https://example.org", SLOT="0")
    if requires:
        fields["BDEPEND"] = requires
    recipe = "EAPI=8\n" + "".join(f'{k}="{v}"\n' for k, v in fields.items()) + INSTALL
    fields.update(EAPI="8", DEFINED_PHASES="compile install",
                  _md5_=hashlib.md5(recipe.encode(), usedforsecurity=False).hexdigest())
    write(repo / CP / f"tool-{version}.ebuild", recipe)
    write(repo / "metadata/md5-cache" / f"{CP}-{version}",
          "".join(f"{k}={v}\n" for k, v in fields.items()))
    git(repo, "add", "-A")
    git(repo, "commit", "-qm", str(version))
    return git(repo, "rev-parse", "HEAD")


def check(root, binary):
    helpers["prepare"](root)
    run = helpers["isolated_runner"](root, binary)
    repo = root / "var/db/repos/gentoo"
    world = root / "var/lib/portage/world"
    version_file = root / "opt/git-rescue/version"
    db = root / "var/db/pkg/app-misc"

    def verify(version):
        if version == 3 and (version_file.parent / "built-with").read_text().strip() != "2":
            raise RuntimeError("Version 3 did not build with the installed version 2 payload")
        if version_file.read_text().strip() != str(version) or world.read_text().strip():
            raise RuntimeError("Unexpected installed payload or world selection")
        if sorted(p.name for p in db.glob("tool-*")) != [f"tool-{version}"]:
            raise RuntimeError("Unexpected installed package versions")

    def install(version):
        args = ["--oneshot", "install", f"={CP}-{version}::gentoo"]
        plan = f"/install-{version}.json"
        run(["/arise", "index"], 0)
        run(["/arise", "--pretend", "--save-plan", plan, *args], 0)
        run(["/arise", "--approve-plan", plan, *args], 0)
        verify(version)

    git(repo, "init", "-q", "-b", "master")
    commit(repo, 1)
    install(1)
    middle = commit(repo, 2)
    head = commit(repo, 3, requires=f"={CP}-2")
    run(["/arise", "index"], 0)
    target = f"={CP}-3::gentoo"
    blocked = run(["/arise", "--pretend", "--oneshot", "install", target], 1)
    if CP + "-2" not in blocked:
        raise RuntimeError(blocked)
    print("Confirmed the direct upgrade fails on the missing build dependency")
    preview = json.loads(run(["/arise", "--json", "rescue", "history", target], 0))
    pins = [(s["target"], s["inputs"]["commit"]) for s in preview["stages"]]
    if pins != [(f"={CP}-2::gentoo", middle), (target, head)]:
        raise RuntimeError(preview)
    verify(1)

    def verify_head():
        if (git(repo, "rev-parse", "HEAD") != head or git(repo, "status", "--porcelain")
                or git(repo, "branch", "--show-current") != "master"):
            raise RuntimeError("The original checkout changed")

    verify_head()
    print("Verified both pins and unchanged checkout, payload, installed versions, and world")
    mirror = root / "mirror"
    git(repo, "clone", "-q", "--no-local", "--bare", str(repo), str(mirror))
    git(repo, "remote", "add", "origin", "/mirror")
    git(repo, "update-ref", "refs/remotes/origin/master", head)
    git(repo, "branch", "--set-upstream-to=origin/master", "master")
    clean = ["/arise", "--json", "clean", "git"]
    report = json.loads(run([*clean, "--pretend", "--apply"], 0))["results"][0]
    if not report["preview"] or git(repo, "rev-list", "--count", "HEAD") != "3":
        raise RuntimeError(report)
    report = json.loads(run([*clean, "--apply"], 0))["results"][0]
    if report["preview"] or git(repo, "rev-list", "--count", "HEAD") != "1":
        raise RuntimeError(report)
    verify_head()
    offline = json.loads(run(["/arise", "--json", "rescue", "history", target], 1))
    if offline["search"]["stop"] != "shallow" or offline["stages"]:
        raise RuntimeError(offline)
    deeper = json.loads(run(["/arise", "--json", "rescue", "history", "--fetch", target], 0))
    if deeper["stages"] != preview["stages"] or git(repo, "rev-list", "--count", "HEAD") != "1":
        raise RuntimeError(deeper)
    verify(1)
    verify_head()
    print("Trimmed to one commit and recovered identical stages from a mirror without deepening the checkout")
    # Only the generated fixture is trusted here. Never execute a preview as a script.
    clone = root.parent / "clone"
    original = root.parent / "original"
    git(repo, "clone", "-q", "--no-local", "--no-checkout", str(mirror), str(clone))
    git(clone, "checkout", "--detach", "-q", middle)
    repo.rename(original)
    clone.rename(repo)
    try:
        install(2)
    finally:
        repo.rename(clone)
        original.rename(repo)
    install(3)
    verify_head()
    run(["/arise", "doctor", "vdb"], 0)
    print("Built 1 -> 2 -> 3 with separate approvals and verified the final VDB")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="arise-git-rescue-") as temp:
        check(Path(temp) / "root", args.binary.resolve(strict=True))
