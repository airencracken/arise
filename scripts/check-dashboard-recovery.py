"""Drive mixed dashboard approvals and CLI recovery in disposable Gentoo roots."""
import json
from pathlib import Path
import runpy
import tempfile

HERE = Path(__file__).resolve().parent
lab = runpy.run_path(str(HERE / "check-parallel-resume.py"))
interact = runpy.run_path(str(HERE / "check-explore.py"))["interact"]
write = lab["write"]
alpha, bravo, charlie, delta = lab["ATOMS"][:4]
discard = [(b"Discard pending", b"y")]
# Packages are sorted by name. Request two builds and a separate removal.
mixed = [(b"Parallel checkpoint fixture", b"+j+j-P"), (b"Review install", b"A")]


def cli(root, *args):
    return lab["isolated_runner"](root, Path("arise").resolve())(["/arise", *args], 0)


def dashboard(root, *args):
    return lab["isolated_command"](root, Path("arise-tui").resolve()) + [
        "--setenv", "TERM", "xterm-256color", *args]


def prepare(root):
    lab["prepare"](root)
    repo = root / "var/db/repos/gentoo"
    write(repo / alpha / "alpha-1.ebuild", lab["EBUILD"] + 'IUSE="extra"\n')
    write(repo / bravo / "bravo-1.ebuild", lab["EBUILD"] + f'BDEPEND="{alpha}"\n')
    (root / "etc/portage/package.use").mkdir()
    cli(root, "index")
    cli(root, "--oneshot", "install", charlie)


def check_packages(root, expected):
    records = root / "var/db/pkg"
    assert {str(p.parent.relative_to(records)) for p in records.glob("*/*/CONTENTS")} == {
        cp + "-1" for cp in expected}
    for cp in lab["ATOMS"]:
        obj = "opt/arise-test/" + Path(cp).name + ".o"
        record = records / (cp + "-1")
        assert record.exists() == (root / obj).exists() == (cp in expected), cp
        if cp in expected:
            assert (root / obj).read_bytes().startswith(b"\x7fELF")
            assert obj in (record / "CONTENTS").read_text()


def check_approvals(root):
    prepare(root)
    search = dashboard(root, "/arise", "search", "--tui", "app-misc")
    world = root / "var/lib/portage/world"
    flags = root / "etc/portage/package.use"
    use = [(b"Parallel checkpoint fixture", b"jj-k+kp"), (b"D DOT", b" P"),
           (b"Review package.use", b"A")]

    def change_policy():
        write(flags / "local", "app-misc/alpha -extra\n")
        return b"y"

    def change_installed():
        cli(root, "--oneshot", "install", delta)
        return b"y"

    interact(search, use + [(b"Apply package.use", change_policy), (b"state changed", b"q")] + discard)
    assert not list(flags.glob("zzzz-arise-*"))
    check_packages(root, [charlie])
    interact(search, use + [(b"Apply package.use", b"nq")] + discard)
    assert not list(flags.glob("zzzz-arise-*"))
    transcript = interact(search, use + [
        (b"Apply package.use", b"y"), (b"Review install", b"A"),
        (b"Apply install", change_installed), (b"Stage failed", b"q")] + discard)
    assert b"does not match current verified plan" in transcript, transcript[-3200:]
    assert [f.read_text() for f in flags.glob("zzzz-arise-*")] == ["app-misc/alpha:0 extra\n"]
    check_packages(root, [charlie, delta])
    assert not world.read_text().strip()
    interact(search, mixed + [(b"Apply install", b"y"), (b"Review uninstall", b"A"),
                              (b"Apply uninstall", b"nq")] + discard)
    check_packages(root, [alpha, bravo, charlie, delta])
    assert "extra" in (root / "var/db/pkg/app-misc/alpha-1/USE").read_text().split()
    assert set(world.read_text().splitlines()) == {alpha, bravo}
    print("Stale policy and installed records refused. Only approved stages committed.")


# Signal only the dashboard's approved install child, after the second
# package has started compiling and the first package has committed.
INTERRUPT = r'''
parent=$$
(
    for ((n=0; n<400; n++)); do
        if [[ -e /var/db/pkg/app-misc/alpha-1/CONTENTS ]] &&
            [[ -n $(find /var/tmp/arise -name arise-checkpoint-ready -print -quit 2>/dev/null) ]]; then
            for file in /proc/[0-9]*/cmdline; do
                mapfile -t -d '' args < "$file" || continue
                [[ " ${args[*]} " == *" --approve-plan-sha256="*" install app-misc/alpha app-misc/bravo " ]] || continue
                dir=${file%/*}
                [[ $(awk '/^PPid:/ {print $2}' "$dir/status") == "$parent" ]] || continue
                kill -TERM "${dir##*/}" && exit 0
            done
        fi
        sleep .025
    done
    exit 1
) </dev/null >/dev/null 2>&1 &
exec /arise search --tui app-misc
'''


def interrupt(root):
    prepare(root)
    (root / "hold-bravo").touch()
    transcript = interact(dashboard(root, "/bin/bash", "-c", INTERRUPT),
                          mixed + [(b"Apply install", b"y"), (b"--pretend --resume", b"q")] + discard)
    assert b"A checkpoint exists at " in transcript and b"Install interrupted" in transcript
    check_checkpoint(root)


def check_checkpoint(root):
    check_packages(root, [alpha, charlie])
    assert not (root / "var/lib/portage/world").read_text().strip()
    state = json.loads((root / "var/tmp/arise/resume").read_text())
    assert [(p["cpv"], p["completed"]) for p in state["packages"]] == [
        (alpha + "-1", True), (bravo + "-1", False)], state
    assert state["world_selections"] == [alpha, bravo]
    journals = json.loads(cli(root, "--json", "recover", "status"))
    assert len(journals) == 2 and all(j["status"] == "committed" for j in journals), journals
    print("Two committed journals. Only bravo remains and the separate removal was not started.")


def resume(root):
    check_checkpoint(root)
    (root / "hold-bravo").unlink()
    plan = json.loads(cli(root, "--json", "--pretend", "--resume"))
    assert [a["cpv"] for a in plan["actions"]] == [bravo + "-1"], plan
    assert not plan.get("uninstall") and plan["resolution"]["verified"]
    cli(root, "--approve-plan-sha256=" + plan["plan_sha256"], "--resume")
    verify(root)


def verify(root):
    check_packages(root, [alpha, bravo, charlie])
    assert not (root / "var/tmp/arise/resume").exists()
    assert set((root / "var/lib/portage/world").read_text().splitlines()) == {alpha, bravo}
    journals = json.loads(cli(root, "--json", "recover", "status"))
    assert len(journals) == 3 and all(j["status"] == "committed" for j in journals), journals
    interact(dashboard(root, "/arise", "--pretend", "search", "--tui", "app-misc"),
             [(b"3 installed packages", b"P"), (b"Nothing staged", b"q")])
    interact(dashboard(root, "/arise", "--pretend", "tui"), [
        (b"s Sort", b"\x10"), (b"Find a tool", b"world plan\r"), (b"verified", b"P"),
        (b"0 builds", b"q")] + discard)
    print("CLI resume, world, payloads, and empty dashboard world plan verified.")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        check_approvals(Path(tmp))
    with tempfile.TemporaryDirectory() as tmp:
        interrupt(Path(tmp))
        resume(Path(tmp))
