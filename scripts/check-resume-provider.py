#!/usr/bin/env python3
"""Resume a consumer rebuild without reintroducing a held subslot upgrade."""
from pathlib import Path
import json
import runpy
import sys
import tempfile

cycles = runpy.run_path(str(Path(__file__).with_name("check-world-cycles.py")))


def check(root, binary):
    cycles["prepare"](root)
    run = cycles["helpers"]["isolated_runner"](root, binary)
    repo = root / "var/db/repos/gentoo/app-misc"
    vdb = root / "var/db/pkg/app-misc"
    client = repo / "client/client-1.ebuild"
    with client.open("a") as recipe:
        recipe.write('\nsrc_compile() { [[ ! -e /hold ]] || die "pause client rebuild"; }\n')
    run(["/arise", "index"], 0)
    run(["/arise", "install", "app-misc/client"], 0)
    world = root / "var/lib/portage/world"
    initial = world.read_bytes()
    witness = root / "var/log/witness"
    witness.write_text("")
    for name in ("client", "library"):
        (vdb / f"{name}-1/ARISE_PHASE_ENV_ABI").write_text("4\n")
    (repo / "library/library-1.ebuild").unlink()
    (root / "incoming/library/library-2.ebuild").rename(repo / "library/library-2.ebuild")
    run(["/arise", "index"], 0)
    default = json.loads(run(["/arise", "--json", "-puDN", "@world"], 0))
    if (not default["complete"] or default.get("deferred_updates")
            or not any("removal hooks of app-misc/client-1" in w for w in default["warnings"])):
        raise RuntimeError(default)
    # Only the PMS policy holds the provider. Resume must recover that
    # policy from the checkpoint without an environment or flag override.
    strict = ["/arise", "--strictness=pms"]
    plan = json.loads(run([*strict, "--json", "-puDN", "@world"], 0))
    if plan.get("deferred_updates", {}).get("packages") != ["app-misc/library-2"]:
        raise RuntimeError(plan)
    hold = root / "hold"
    hold.touch()
    failure = run([*strict, "-uDN", "@world"], 1)
    if "pause client rebuild" not in failure:
        raise RuntimeError(failure)
    hold.unlink()
    checkpoint = root / "var/tmp/arise/resume"
    saved = checkpoint.read_bytes()
    targets = [p["cpv"] for p in json.loads(saved)["packages"] if not p["completed"]]
    if targets != ["app-misc/client-1"]:
        raise RuntimeError(targets)
    # An explicit request for both actions still has an actual phase conflict.
    blocked = run([*strict, "--pretend", "=app-misc/client-1", "=app-misc/library-2"], 1)
    if not (0 <= blocked.find("Total:") < blocked.find("Conflicts:") < blocked.find("pkg_postrm")
            < blocked.find("Cannot proceed") and "1 conflict," in blocked):
        raise RuntimeError(blocked)
    mismatch = run(["/arise", "--strictness=portage", "--pretend", "--resume"], 1)
    if "--strictness conflicts" not in mismatch or checkpoint.read_bytes() != saved:
        raise RuntimeError(mismatch)
    preview = json.loads(run(["/arise", "--json", "--pretend", "--resume"], 0))
    if (preview["options"].get("strictness", "pms") != "pms" or not preview["resolution"]["verified"] or preview["conflicts"] or preview.get("deferred_updates")
            or [a["cpv"] for a in preview["actions"]] != targets or checkpoint.read_bytes() != saved):
        raise RuntimeError(preview)
    run(["/arise", "--resume"], 0)
    if checkpoint.exists() or world.read_bytes() != initial or (vdb / "library-2").exists():
        raise RuntimeError("Unexpected queue, world, or provider after resume")
    if "app-misc/library:0/1=" not in (vdb / "client-1/RDEPEND").read_text():
        raise RuntimeError("Lost installed slot binding")
    hooks = witness.read_text().splitlines()
    if sorted(hooks) != sorted(f"{phase} client library 1" for phase in ("preinst", "prerm", "postrm")):
        raise RuntimeError(hooks)
    print("Resumed the saved rebuild with library 1 present in preinst, prerm, postrm, and the final binding")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="arise-resume-provider-") as path:
        check(Path(path), Path(sys.argv[1]).resolve(strict=True))
