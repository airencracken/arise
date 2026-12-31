#!/usr/bin/env python3
"""Exercise CLI checkpoints and guided repair in a disposable Gentoo root. Requires bwrap and script."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

ATOMS = ["app-misc/" + name for name in ("alpha", "bravo", "charlie", "delta", "echo", "foxtrot")]
EBUILD = r'''EAPI=8
DESCRIPTION="Parallel checkpoint fixture"
HOMEPAGE="https://example.org"
LICENSE="MIT"
KEYWORDS="amd64"
SLOT="0"
S="${WORKDIR}"
src_compile() {
	if [[ -e /hold-${PN} ]]; then
		: > "${T}/arise-checkpoint-ready" || die
		sleep 45
	fi
	printf 'int demo(void){return 42;}\n' > demo.c || die
	gcc -c demo.c -o "${PN}.o" || die
}
src_install() {
	insinto /opt/arise-test
	doins "${PN}.o"
}
'''
SIGNAL = r'''
first=$1
shift
/arise "$@" &
worker=$!
# CONTENTS may be visible during postinst. Interrupt only once the next
# build is running, after the previous transaction and its hooks finished.
for ((n=0;n<800;n++)); do
	if [[ -e "/var/db/pkg/$first/CONTENTS" ]] &&
		[[ -n $(find /var/tmp/arise -name arise-checkpoint-ready -print -quit) ]]; then
		kill -TERM "$worker" || exit 2
		break
	fi
	kill -0 "$worker" 2>/dev/null || break
	sleep .05
done
wait "$worker"
'''


def write(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text)


def prepare(root, *, host_config=True):
    for name in ("tmp", "root", "var/tmp", "var/db/pkg", "var/log", "var/cache/distfiles", "etc/env.d"):
        (root / name).mkdir(parents=True)
    if host_config:
        for name in ("passwd", "group", "ld.so.cache", "sandbox.conf"):
            shutil.copyfile("/etc/" + name, root / "etc" / name)
        # Gentoo's glibc entry preserves GCC's runtime library directories when
        # the first successful merge regenerates the linker's cache.
        shutil.copyfile("/etc/env.d/00glibc", root / "etc/env.d/00glibc")
        for name in ("sandbox.d", "ld.so.conf.d"):
            shutil.copytree("/etc/" + name, root / "etc" / name)
    repo = root / "var/db/repos/gentoo"
    write(repo / "metadata/layout.conf", "masters =\nthin-manifests = true\ncache-formats = md5-dict\n")
    write(repo / "profiles/repo_name", "gentoo\n")
    write(repo / "licenses/MIT", "MIT\n")
    write(repo / "profiles/categories", "app-misc\n")
    write(repo / "profiles/arch.list", "amd64\n")
    write(repo / "profiles/local/eapi", "8\n")
    write(repo / "profiles/local/make.defaults", 'ARCH="amd64"\nCHOST="x86_64-pc-linux-gnu"\n')
    write(root / "etc/portage/repos.conf", "[gentoo]\nlocation = /var/db/repos/gentoo\n")
    write(root / "etc/portage/make.conf", 'ACCEPT_KEYWORDS="amd64"\nACCEPT_LICENSE="*"\nFEATURES="-userpriv -news -splitdebug"\n')
    (root / "etc/portage/make.profile").symlink_to("/var/db/repos/gentoo/profiles/local")
    write(root / "var/lib/portage/world", "")
    for atom in ATOMS:
        write(repo / atom / (Path(atom).name + "-1.ebuild"), EBUILD)


def isolated_command(root, binary):
    base = ["bwrap", "--unshare-all", "--uid", "0", "--gid", "0", "--die-with-parent",
            "--new-session", "--clearenv", "--bind", str(root), "/", "--dev", "/dev",
            "--proc", "/proc", "--tmpfs", "/dev/shm",
            "--chdir", "/root"]
    for path in ("/usr", "/bin", "/lib", "/lib64", "/sbin"):
        base.extend(["--ro-bind", path, path])
    if binary is not None:
        base.extend(["--ro-bind", str(binary), "/arise"])
    else:
        # A standalone launch must have no working fallback on the host PATH.
        for directory in ("/usr/sbin", "/usr/bin", "/sbin", "/bin"):
            installed = Path(directory) / "arise"
            if installed.is_file():
                base.extend(["--ro-bind", "/dev/null", str(installed)])
    for key, value in dict(PATH="/usr/sbin:/usr/bin:/sbin:/bin", SHELL="/bin/bash",
                           HOME="/root", USER="root", LOGNAME="root", LANG="C", NOCOLOR="true").items():
        base.extend(["--setenv", key, value])

    return base


def isolated_runner(root, binary):
    base = isolated_command(root, binary)

    def run(args, expected, answer=None):
        result = subprocess.run(base + args, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                                text=True, input=answer, timeout=120)
        if result.returncode != expected:
            raise RuntimeError(f"expected exit {expected}, got {result.returncode}\n{result.stdout}")
        return result.stdout

    return run


def check(root, binary):
    prepare(root)
    # A held build owns a shared phase guard. An unrelated install must
    # wait for it, so make each checkpoint a prerequisite of the next
    # batch. The four remaining packages can still build in parallel.
    for i, atom in enumerate(ATOMS[1:]):
        prereq = ATOMS[min(i, 1)]
        recipe = root / "var/db/repos/gentoo" / atom / (Path(atom).name + "-1.ebuild")
        write(recipe, EBUILD + f'BDEPEND="{prereq}"\n')
    run = isolated_runner(root, binary)
    run(["/arise", "index"], 0)
    resume = root / "var/tmp/arise/resume"
    world = root / "var/lib/portage/world"
    for i in range(3):
        for j, atom in enumerate(ATOMS):
            hold = root / ("hold-" + Path(atom).name)
            if i < 2 and j > i:
                hold.touch()
            else:
                hold.unlink(missing_ok=True)
        if i < 2:
            args = ["--jobs=2", "install", *ATOMS] if i == 0 else ["--resume"]
            output = run(["/bin/bash", "-c", SIGNAL, "interrupt", ATOMS[i] + "-1", *args], 130)
            data = json.loads(resume.read_text())
            remaining = [p["cpv"] for p in data["packages"] if not p["completed"]]
            assert remaining == [cp + "-1" for cp in ATOMS[i + 1:]], data
            assert data["world_selections"] == ATOMS and data["options"]["jobs"] == 2, data
            assert "interrupted by user" in output and "checkpoint" in output, output
            assert not world.read_text().strip()
            assert not list((root / "var/log/portage").glob("*.active"))
            print(f"Interruption {i+1} left {len(remaining)} packages queued")
        else:
            run(["/arise", "--resume"], 0)
            assert not resume.exists() and set(world.read_text().splitlines()) == set(ATOMS)
        for j, atom in enumerate(ATOMS):
            record = root / "var/db/pkg" / (atom + "-1") / "CONTENTS"
            payload = root / "opt/arise-test" / (Path(atom).name + ".o")
            assert record.exists() == payload.exists() == (i == 2 or j <= i), atom
            if record.exists():
                assert payload.read_bytes().startswith(b"\x7fELF"), atom
    print("Verified all six source builds and final world selections")
    check_guided_rescue(root, run)


def check_guided_rescue(root, run):
    world = root / "var/lib/portage/world"
    selections = world.read_bytes()
    old = root / "var/db/pkg/app-misc/alpha-1"
    bad = old / "RDEPEND"
    write(bad, "app-misc/missing\n")
    assert "doctor deps" in run(["/arise", "doctor", "rescue"], 1)
    # A missing dependency with no usable replacement must never prompt.
    recipe = root / "var/db/repos/gentoo/app-misc/alpha/alpha-1.ebuild"
    write(recipe, EBUILD + 'RDEPEND="app-misc/missing"\n')
    run(["/arise", "index"], 0)
    terminal = ["/usr/bin/script", "-qefc", "/arise rescue", "/dev/null"]
    out = run(terminal, 1, "yes\n")
    assert "No verified repair plan" in out and "[y/N]" not in out, out

    # Simulate a Portage-only machine with an available upgrade but no index.
    write(root / "var/db/repos/gentoo/app-misc/alpha/alpha-2.ebuild", EBUILD)
    index = root / "var/lib/arise/data"
    index.rename(index.with_name("prior-index"))
    assert "index declined" in run(terminal, 1, "n\n") and not index.exists()
    out = run(terminal, 1, "yes\nn\n")
    assert "app-misc/alpha-2" in out and "repair declined" in out, out
    assert "terminal" in run(["/arise", "rescue"], 1, "yes\n")
    preview = json.loads(run(["/arise", "--pretend", "--json", "rescue"], 0))
    assert preview["complete"] and preview["recovery_packages"] == ["app-misc/alpha-1"], preview
    sets = root / "var/cache/binpkgs/.arise-recovery/sets"
    assert bad.read_text() == "app-misc/missing\n" and not sets.exists()

    out = run(terminal, 0, "yes\n")
    assert "Package records and static checks passed" in out and "Functional checks pending" in out and "Back up and apply" in out, out
    assert not old.exists() and (old.parent / "alpha-2/CONTENTS").is_file()
    assert list(sets.glob("*/manifest.json")) and selections == world.read_bytes()
    run(["/arise", "doctor", "rescue"], 0)
    out = run(terminal, 0, "")
    assert "No repairs indicated by static checks" in out and "Installed programs were not run" in out, out
    # The current recipe has no dependencies. A stale installed requirement
    # must remain diagnosable without blocking a rebuild of that same version.
    write(old.parent / "alpha-2/RDEPEND", "app-misc/missing\n")
    assert "doctor deps" in run(["/arise", "doctor", "rescue"], 1)
    out = run(terminal, 0, "yes\n")
    assert "Package records and static checks passed" in out and "Functional checks pending" in out and "reinstall  app-misc/alpha-2" in out, out
    run(["/arise", "doctor", "rescue"], 0)
    assert world.read_bytes() == selections
    check_recovery_reuse(root, run)
    # An old kernel self-test is missing. Even without a repository index
    # the user should get the check to run, never a prompt to start a repair.
    kernel = root / "var/db/pkg/sys-kernel/gentoo-sources-7.1.3"
    for name, value in {"SLOT": "7.1.3", "EAPI": "8", "repository": "gentoo", "CONTENTS": ""}.items():
        write(kernel / name, value)
    write(kernel / "NEEDED.ELF.2", "EM_BPF;/usr/src/linux-7.1.3/tools/testing/selftests/example;;;;em_bpf\n")
    index.rename(index.with_name("repaired-index"))
    out = run(terminal, 1, "yes\n")
    assert "only manual checks remain" in out and "installed --check sys-kernel/gentoo-sources" in out, out
    assert "[y/N]" not in out and not index.exists() and world.read_bytes() == selections, out
    plan = json.loads(run(["/arise", "--json", "rescue", "plan"], 1))
    assert plan["unresolved_checks"] == 1 and not plan["verified"] and not plan["stages"], plan
    print("Verified manual review without index creation or package changes")
    print("Verified guided diagnosis, index setup, refusal, backup, upgrade and same-version repair")


def check_recovery_reuse(root, run):
    # Upgrade three packages that share a directory. Pause after the first
    # merge, then edit one of the two remaining predecessors before resuming.
    targets = ATOMS[1:4]
    repo = root / "var/db/repos/gentoo"
    for atom in targets:
        # Require the incoming version so the held builds cannot start
        # while the first upgrade is waiting for its install guard.
        deps = "" if atom == targets[0] else f'BDEPEND="={targets[0]}-2"\n'
        write(repo / atom / (Path(atom).name + "-2.ebuild"), EBUILD + deps)
    run(["/arise", "index"], 0)
    holds = [root / ("hold-" + Path(atom).name) for atom in targets[1:]]
    for hold in holds:
        hold.touch()
    run(["/bin/bash", "-c", SIGNAL, "interrupt", targets[0] + "-2",
         "--jobs=2", "--update", "install", *targets], 130)
    for hold in holds:
        hold.unlink()
    write(root / "opt/arise-test/delta.o", "locally edited")
    out = run(["/arise", "--verbose", "--resume"], 0)
    assert "Reused 1 of 2 recovery archives" in out and "schema 2" in out, out
    assert "Reused app-misc/charlie-1" in out and "updated directory evidence" in out, out
    assert "Captured app-misc/delta-1" in out and "delta.o" in out, out
    sets = root / "var/cache/binpkgs/.arise-recovery/sets"
    retries = [p for p in sets.glob("*/manifest.json") if json.loads(p.read_text())["schema"] == 2]
    assert len(retries) == 1, retries
    path = "/" + str(retries[0].parent.relative_to(root))
    plan = json.loads(run(["/arise", "--json", "recover", "inspect-set", path], 0))
    artifacts = {item["cpv"]: item for item in plan["artifacts"]}
    assert artifacts["app-misc/charlie-1"]["directory_refresh"]["entries"]
    assert "original_capture" not in artifacts["app-misc/delta-1"]
    print("Verified directory reuse and recapture of edited payload on resume")


def check_schedule(root, binary, smart):
    """Two independent tasks compete with a chain of four for two workers."""
    prepare(root)
    run = isolated_runner(root, binary)
    log = []
    for i, atom in enumerate(ATOMS):
        delay = 2 if i < 2 else 1
        recipe = EBUILD.replace('gcc -c', f'sleep {delay} || die\n    gcc -c')
        if i > 2:
            recipe += f'BDEPEND="{ATOMS[i - 1]}"\n'
        write(root / "var/db/repos/gentoo" / atom / (Path(atom).name + "-1.ebuild"), recipe)
        log.append(f"100:  >>> emerge ({i+1} of 6) {atom}-1::gentoo to /\n")
        log.append(f"{100+delay}:  ::: completed emerge ({i+1} of 6) {atom}-1::gentoo to /\n")
    write(root / "var/log/emerge.log", "".join(log))
    run(["/arise", "index"], 0)
    args = ["--jobs=2", "--jobs-tmpdir-require-free-gb=0"]
    if smart:
        args.append("--smart-jobs")
    args.extend(["install", *ATOMS])
    plan = json.loads(run(["/arise", "--pretend", "--json", *args], 0))
    assert plan["complete"] and len(plan["actions"]) == len(ATOMS), plan
    if smart:
        assert plan["schedule"]["mode"] == "critical-path", plan.get("schedule")
    start = time.monotonic()
    output = run(["/arise", "--approve-plan-sha256", plan["plan_sha256"], *args], 0)
    elapsed = time.monotonic() - start
    assert set((root / "var/lib/portage/world").read_text().split()) == set(ATOMS)
    for atom in ATOMS:
        assert (root / "var/db/pkg" / (atom + "-1") / "CONTENTS").exists()
        assert (root / "opt/arise-test" / (Path(atom).name + ".o")).read_bytes().startswith(b"\x7fELF")
    launches = [line.split("app-misc/")[-1].split(":")[0] for line in output.splitlines()
                if "Building package (" in line]
    if smart:
        assert "charlie-1" in launches[:2], output
    print(json.dumps(dict(smart=smart, seconds=round(elapsed, 3), launches=launches,
                          schedule=plan.get("schedule"))), flush=True)


def check_resources(root, binary):
    """Learn from real workers, then compare roomy and constrained replays."""
    prepare(root)
    run = isolated_runner(root, binary)
    atoms = ATOMS[:3]
    helper = r"""
    cat > resident.c <<'END'
#include <stdio.h>
#include <stdlib.h>
#include <time.h>
#include <unistd.h>
static double now(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return ts.tv_sec + ts.tv_nsec * 1e-9;
}
int main(int argc, char **argv) {
    size_t n = (size_t)atoi(argv[1]) << 20;
    volatile char *buf = malloc(n);
    if (!buf) return 1;
    for (size_t i = 0; i < n; i += 4096) buf[i] = 1;
    double start = now();
    sleep(2);
    printf("%.6f %.6f\n", start, now());
    return 0;
}
END
    gcc resident.c -o resident || die
    ./resident MEMORY > "${PN}.time" || die
"""
    for i, atom in enumerate(atoms):
        recipe = EBUILD.replace('gcc -c', helper.replace('MEMORY', '96' if i < 2 else '1') + '    gcc -c')
        recipe = recipe.replace('doins "${PN}.o"', 'doins "${PN}.o" "${PN}.time"')
        write(root / "var/db/repos/gentoo" / atom / (Path(atom).name + "-1.ebuild"), recipe)
    run(["/arise", "index"], 0)
    for jobs, memory in [(1, 512), (3, 512), (3, 160)]:
        # Keep timing history empty to isolate admission from ready ranking.
        write(root / "var/log/emerge.log", "")
        args = [f"--jobs={jobs}", "--jobs-tmpdir-require-free-gb=0", "--smart-jobs",
                f"--jobs-memory-mib={memory}", "--jobs-cpus=4", "install", *atoms]
        plan = json.loads(run(["/arise", "--pretend", "--json", *args], 0))
        assert plan["complete"] and len(plan["actions"]) == len(atoms), plan
        costs = plan["options"].get("resources", {}).get("costs", [])
        if jobs > 1:
            assert len(costs) == 3 and min(c["memory_mib"] for c in costs[:2]) >= 90, costs
            assert costs[2]["memory_mib"] < 50 and all(c["millicpu"] > 0 for c in costs), costs
        start = time.monotonic()
        output = run(["/arise", "--approve-plan-sha256", plan["plan_sha256"], *args], 0)
        elapsed = time.monotonic() - start
        intervals = []
        for atom in atoms:
            base = root / "opt/arise-test" / Path(atom).name
            assert base.with_suffix(".o").read_bytes().startswith(b"\x7fELF")
            intervals.append(list(map(float, base.with_suffix(".time").read_text().split())))
        origin = min(a for a, b in intervals)
        relative = [[round(t - origin, 3) for t in pair] for pair in intervals]
        print(json.dumps(dict(jobs=jobs, memory_mib=memory, seconds=round(elapsed, 3),
                              costs=costs, intervals=relative)), flush=True)
        if jobs > 1:
            a, b, c = intervals
            assert max(a[0], c[0]) < min(a[1], c[1]), output
            assert (max(a[0], b[0]) < min(a[1], b[1])) == (memory == 512), output


def build_interruption_binary(directory, finalizing=False):
    """Instrument only a temporary test binary, never the recovery CLI."""
    repo = Path(__file__).resolve().parents[1]
    original = repo / "internal/merge/merge.go"
    source = original.read_text()
    point = "if err := j.Commit(); err != nil {" if finalizing else "if cfg.AfterPayloadSync != nil {"
    assert source.count(point) == 1, "review the payload sync boundary"
    hook = '''if cfg.Category == "app-misc" && cfg.Package == "bravo" {
            fmt.Fprintln(os.Stderr, "Test interruption after payload sync, before journal commit")
            panic(syscall.Kill(os.Getpid(), syscall.SIGKILL))
        }
        '''
    replacement = directory / "merge.go"
    replacement.write_text(source.replace(point, hook + point))
    overlay = directory / "overlay.json"
    overlay.write_text(json.dumps({"Replace": {str(original): str(replacement)}}))
    binary = directory / "inject"
    subprocess.run(["go", "build", "-overlay", str(overlay), "-o", str(binary), "./cmd/arise"],
                   cwd=repo, env=dict(os.environ, CGO_ENABLED="0"), check=True)
    return binary


def prepare_interruption(root, binary, inject, usepkg):
    prepare(root)
    shutil.copy(inject, root / "inject")
    run = isolated_runner(root, binary)
    atoms = ATOMS[:3]
    run(["/arise", "index"], 0)
    options = ["--jobs=1", "--jobs-tmpdir-require-free-gb=0"]
    if usepkg:
        for atom in atoms:
            run(["/arise", "--buildpkgonly", "install", atom], 0)
        options.append("--usepkgonly")
    return run, [*options, "install", *atoms]


def check_precommit_loss(root, binary, inject, usepkg, finalizing=False):
    run, args = prepare_interruption(root, binary, inject, usepkg)
    out = run(["/bin/bash", "-c", '/inject "$@"', "crash", *args], 137)
    assert "Test interruption after payload sync" in out, out
    atoms = ATOMS[:3]
    tmp = root / "var/tmp/arise"
    resume = tmp / "resume"
    world = root / "var/lib/portage/world"
    db = root / "var/db/pkg"
    payload = root / "opt/arise-test"
    original = resume.read_bytes()
    state = json.loads(original)
    assert state["world_selections"] == atoms and state["options"]["jobs"] == 1, state
    assert state["options"]["usepkgonly"] == usepkg and state["options"]["root"] == "/", state
    assert [(p["cpv"], p["completed"], p.get("finalizing", False)) for p in state["packages"]] == [
        (atom + "-1", i == 0, finalizing and i == 1) for i, atom in enumerate(atoms)], state
    assert not world.read_bytes() and not (payload / "charlie.o").exists()
    files = [db / (a + "-1/CONTENTS") for a in atoms[:2]] + [payload / "alpha.o", payload / "bravo.o"]
    saved = {p: p.read_bytes() for p in [*files, world, resume]}
    markers = list((root / "var/log/portage").glob("*.active"))
    assert len(markers) == (0 if usepkg else 1), markers
    for marker in markers:
        assert "bravo-1" in marker.name and marker.read_text().strip() == "/" + marker.with_suffix("").relative_to(root).as_posix()
        assert marker.with_suffix("").is_file()
    work = json.loads(run(["/arise", "--json", "rescue", "work", "--clean"], 0))
    assert len(work) == (1 if usepkg else 2) and all(row["status"] == "recent" for row in work), work
    status = run(["/arise", "recover", "status"], 0)
    assert status.count("\tactive\t") == status.count("\tcommitted\t") == 1, status
    for flags in [["--pretend"], ["--skipfirst"], []]:
        out = run(["/arise", *flags, "--resume"], 1)
        assert ("finalization" if finalizing else "arise recover status") in out and "Proposed actions" not in out, out
    rollback = ["recover", "rollback", "--all-active"]
    assert "Would roll back" in run(["/arise", "--pretend", *rollback], 0)
    assert run(["/arise", "recover", "status"], 0) == status
    assert all(p.read_bytes() == data for p, data in saved.items())
    assert "status=rolled-back" in run(["/arise", *rollback], 0)
    assert not (db / "app-misc/bravo-1").exists() and not (payload / "bravo.o").exists()
    assert not world.read_bytes() and resume.read_bytes() == original
    if finalizing:
        # Once BeginResumeCommit is durable, a generic resume cannot
        # distinguish a missing commit from an interrupted postinstall.
        for flags in [["--resume"], ["maintain", "resume", "--fix"]]:
            out = run(["/arise", *flags], 1)
            assert "finalization" in out and "app-misc/bravo" in out, out
            assert resume.read_bytes() == original and not world.read_bytes()
            assert not (payload / "bravo.o").exists() and not (payload / "charlie.o").exists()
        print("Preserved finalizing checkpoint after rollback:", "binary" if usepkg else "source")
        return
    assert "conflicts" in run(["/arise", "--jobs=2", "--resume"], 1)
    assert "different ROOT" in run(["/usr/bin/env", "ROOT=/other", "/arise",
                                    "--resume-file", "/var/tmp/arise/resume", "--resume"], 1)
    state["options"]["python_repair"] = "a" * 64
    foreign = tmp / "foreign"
    foreign.write_text(json.dumps(state))
    assert "Python repair cohort" in run(["/arise", "--resume-file", "/var/tmp/arise/foreign", "--resume"], 1)
    assert json.loads(foreign.read_bytes()) == state and resume.read_bytes() == original
    plan = json.loads(run(["/arise", "--pretend", "--json", "--resume"], 0))
    assert plan["complete"] and plan["options"]["world_selections"] == atoms and plan["options"]["jobs"] == 1
    assert plan["targets"] == ["=" + a + "-1:0" for a in atoms[1:]]
    assert [(a["cpv"], a["action"], a["merge_type"]) for a in plan["actions"]] == [
        (atom + "-1", "install", "binary" if usepkg else "source") for atom in atoms[1:]], plan["actions"]
    run(["/arise", "--resume"], 0)
    assert not resume.exists() and world.read_text().splitlines() == atoms
    assert files[0].read_bytes() == saved[files[0]] and files[2].read_bytes() == saved[files[2]]
    for atom in atoms:
        obj = payload / (Path(atom).name + ".o")
        assert obj.read_bytes().startswith(b"\x7fELF")
        assert str(obj.relative_to(root)) in (db / (atom + "-1/CONTENTS")).read_text()
    assert "\tactive\t" not in run(["/arise", "recover", "status"], 0)
    # Age only the tracked fixture trees. Keep the interrupted build log as evidence.
    for row in work:
        tree = tmp / row["path"]
        for path in [*tree.rglob("*"), tree, tmp / (".arise-work-" + tree.name)]:
            os.utime(path, (1, 1), follow_symlinks=False)
    assert "abandoned" in run(["/arise", "--pretend", "rescue", "work", "--clean"], 0)
    assert run(["/arise", "rescue", "work", "--clean"], 0).count("removed") == len(work)
    assert not any((tmp / row["path"]).exists() for row in work)
    assert list((root / "var/log/portage").glob("*.active")) == markers
    assert all(m.with_suffix("").is_file() for m in markers)
    print("Verified rollback and exact resume after precommit loss:", "binary" if usepkg else "source")


def check_commit_loss(root, binary):
    """Lose the coordinator after commit and before postinst completes."""
    prepare(root)
    run = isolated_runner(root, binary)
    recipe = root / "var/db/repos/gentoo/app-misc/alpha/alpha-1.ebuild"
    write(recipe, EBUILD + r'''
pkg_postinst() {
	: > "${T}/arise-finalizing" || die
	sleep 45
}
''')
    interrupt = r'''
/arise --jobs=2 install app-misc/alpha app-misc/bravo &
worker=$!
for ((n=0;n<800;n++)); do
	if [[ -n $(find /var/tmp/arise -name arise-finalizing -print -quit 2>/dev/null) ]]; then
		kill -KILL "$worker" || exit 2
		wait "$worker"
		exit "$?"
	fi
	kill -0 "$worker" 2>/dev/null || break
	sleep .05
done
exit 3
'''
    # Keep the second action pending until the first finishes its hooks.
    write(root / "var/db/repos/gentoo/app-misc/bravo/bravo-1.ebuild",
          EBUILD + 'BDEPEND="app-misc/alpha"\n')
    run(["/arise", "index"], 0)
    run(["/bin/bash", "-c", interrupt], 137)
    resume = root / "var/tmp/arise/resume"
    state = json.loads(resume.read_bytes())
    assert state["world_selections"] == ATOMS[:2] and state["options"]["jobs"] == 2, state
    assert [(p["cpv"], p["completed"], p.get("finalizing", False)) for p in state["packages"]] == [
        ("app-misc/alpha-1", False, True), ("app-misc/bravo-1", False, False)], state
    payload = root / "opt/arise-test/alpha.o"
    record = root / "var/db/pkg/app-misc/alpha-1/CONTENTS"
    world = root / "var/lib/portage/world"
    assert payload.read_bytes().startswith(b"\x7fELF") and b"/opt/arise-test/alpha.o" in record.read_bytes()
    saved = {p: p.read_bytes() for p in [resume, payload, record, world]}
    for args in [["--resume"], ["maintain", "resume", "--check"], ["maintain", "resume", "--fix"]]:
        output = run(["/arise", *args], 1)
        assert "finalization" in output and "app-misc/alpha" in output, output
        assert all(p.read_bytes() == contents for p, contents in saved.items()), output
        assert not (root / "var/db/pkg/app-misc/bravo-1").exists()
    print("Verified blocked replay and preserved checkpoint after coordinator loss during postinst")


def check_worker_loss(root, binary):
    """Lose a compile worker while it holds a jobserver, then resume."""
    prepare(root)
    run = isolated_runner(root, binary)
    atoms = ATOMS[:2]
    crash = root / "lose-worker"
    crash.touch()
    src = EBUILD.replace("src_compile() {", """src_compile() {
    [[ $MAKEFLAGS == *--jobserver-auth=fifo:* ]] || die "no compiler pool"
    if [[ -f /lose-worker ]]; then
        echo "terminating fixture worker"
        kill -KILL "$BASHPID"
    fi""")
    write(root / "var/db/repos/gentoo/app-misc/alpha/alpha-1.ebuild", src)
    run(["/arise", "index"], 0)
    args = ["--jobs=2", "--compiler-jobs=3", "--jobs-tmpdir-require-free-gb=0", "install", *atoms]
    output = run(["/arise", *args], 1)
    resume = root / "var/tmp/arise/resume"
    world = root / "var/lib/portage/world"
    assert resume.is_file(), output
    data = json.loads(resume.read_text())
    assert data["options"]["compiler_jobs"] == 3 and data["world_selections"] == atoms, data
    assert [p["cpv"] for p in data["packages"] if not p["completed"]] == [a + "-1" for a in atoms], data
    assert not world.read_text().strip()
    assert not list((root / "var/db/pkg").glob("*/*/CONTENTS"))
    assert not list(root.rglob(".arise-jobs-*"))
    assert not list((root / "var/log/portage").glob("*.active"))
    crash.unlink()
    plan = json.loads(run(["/arise", "--json", "--pretend", "--resume"], 0))
    assert plan["options"]["compiler_jobs"] == 3 and plan["complete"], plan
    run(["/arise", "--resume"], 0)
    assert set(world.read_text().splitlines()) == set(atoms)
    for atom in atoms:
        assert (root / "var/db/pkg" / (atom + "-1") / "CONTENTS").is_file()
        assert (root / "opt/arise-test" / (Path(atom).name + ".o")).read_bytes().startswith(b"\x7fELF")
    assert not resume.exists() and not list(root.rglob(".arise-jobs-*"))
    print("Recovered both builds and their world selections after worker loss")


def check_compilers(root, binary):
    """Measure actual recipe overlap in two independent package workers."""
    prepare(root)
    run = isolated_runner(root, binary)
    atoms = ATOMS[:2]
    helper = r"""
    cat > task <<'END'
echo "$EPOCHREALTIME" > "$1.start"
sleep 0.45 || exit 1
gcc -c demo.c -o "$1.o" || exit 1
echo "$EPOCHREALTIME" > "$1.end"
END
    [[ $MAKEFLAGS == *--jobserver-auth=fifo:* ]] || die "missing jobserver"
"""
    for atom, tool, count in zip(atoms, ["make", "ninja"], [40, 8]):
        targets = " ".join(f"job{i}" for i in range(count))
        if tool == "make":
            # A normal build has dependency barriers. Make may reuse a slot
            # immediately within a wave. At each barrier it returns all extras.
            waves = [" ".join(f"job{i}" for i in range(j, j + 8)) for j in range(0, count, 8)]
            targets = " .WAIT ".join(waves)
            recipe = "printf 'all: " + targets + "\\njob%%:\\n\\tbash task $@\\n' > Makefile\n    emake || die"
        else:
            recipe = ("printf 'rule cc\\n  command = bash task $out\\n' > build.ninja\n"
                      "    for t in " + targets + "; do echo \"build $t: cc\" >> build.ninja; done\n"
                      "    ninja || die")
        src = EBUILD.replace('gcc -c demo.c -o "${PN}.o" || die', helper + recipe)
        if tool == "ninja":
            src += "src_configure() { sleep 1.2 || die; }\n"
        src = src.replace('insinto /opt/arise-test', '''[[ ${MAKEFLAGS-} != *jobserver* ]] || die "stale jobserver"
    insinto "/opt/arise-test/${PN}"''').replace('doins "${PN}.o"', 'doins job*.start job*.end job*.o')
        write(root / "var/db/repos/gentoo" / atom / (Path(atom).name + "-1.ebuild"), src)
    with (root / "etc/portage/make.conf").open("a") as conf:
        conf.write('MAKEOPTS="-j8 --no-print-directory"\n')
    run(["/arise", "index"], 0)
    args = ["--jobs=2", "--compiler-jobs=4", "--jobs-tmpdir-require-free-gb=0", "install", *atoms]
    plan = json.loads(run(["/arise", "--pretend", "--json", *args], 0))
    assert plan["options"]["compiler_jobs"] == 4 and plan["complete"]
    run(["/arise", "--approve-plan-sha256", plan["plan_sha256"], *args], 0)
    events = []
    for i, count in enumerate([40, 8]):
        for j in range(count):
            path = root / "opt/arise-test" / Path(atoms[i]).name / f"job{j}"
            assert path.with_suffix(".o").read_bytes().startswith(b"\x7fELF")
            for kind, step in [(".start", 1), (".end", -1)]:
                events.append((float(path.with_suffix(kind).read_text()), step, i))
    active = [0, 0]
    states = []
    for stamp, delta, index in sorted(events):
        active[index] += delta
        states.append(tuple(active))
    first = next(i for i, (_, n) in enumerate(states) if n)
    last = max(i for i, (_, n) in enumerate(states) if n)
    print(json.dumps(dict(objects=len(events)//2, peak=max(map(sum, states)),
                          before=max(states[:first], default=None), during=sorted(set(states[first:last+1])),
                          after=max(states[last+1:], default=None))), flush=True)
    assert max(map(sum, states)) == 4 and (2, 2) in states
    assert (4, 0) in states[:first] and (4, 0) in states[last+1:]
    assert not list(root.rglob(".arise-jobs-*"))


def check_removal_loss(root, binary):
    """Kill the coordinator after VDB removal, before the journal commits."""
    prepare(root)
    write(root / "var/db/repos/gentoo/app-misc/alpha/alpha-1.ebuild", EBUILD + r'''
pkg_postrm() {
    : > "${T}/arise-removing" || die
    sleep 45
}
''')
    run = isolated_runner(root, binary)
    run(["/arise", "index"], 0)
    run(["/arise", "install", ATOMS[0]], 0)
    world = root / "var/lib/portage/world"
    payload = root / "opt/arise-test/alpha.o"
    record = root / "var/db/pkg/app-misc/alpha-1/CONTENTS"
    saved = {p: p.read_bytes() for p in (world, payload, record)}
    remove = ["uninstall", ATOMS[0]]
    run(["/arise", "--pretend", "--save-plan", "/remove.json", *remove], 0)
    output = run(["/bin/bash", "-c", r'''
/arise --approve-plan /remove.json uninstall app-misc/alpha &
worker=$!
for ((n=0;n<800;n++)); do
    if [[ -n $(find /var/tmp/arise -name arise-removing -print -quit 2>/dev/null) ]]; then
        kill -KILL "$worker" || exit 2
        wait "$worker"
        exit "$?"
    fi
    kill -0 "$worker" 2>/dev/null || break
    sleep .05
done
exit 3
'''], 137)
    path, = [line.split()[-1] for line in output.splitlines()
             if line.startswith("Published complete pre-removal recovery set ")]
    assert not payload.exists() and not record.exists(), output
    status = run(["/arise", "recover", "status"], 0)
    assert "\tactive\t" in status, status
    restore = ["recover", "restore-set", path]
    for args in [["--pretend", *remove], ["rescue", "cycles"], ["--pretend", *restore], restore]:
        refusal = run(["/arise", *args], 1)
        assert "arise recover status" in refusal, refusal
        assert run(["/arise", "recover", "status"], 0) == status
        assert not payload.exists() and not record.exists()
    rollback = ["recover", "rollback", "--all-active"]
    run(["/arise", "--pretend", *rollback], 0)
    assert not payload.exists() and not record.exists()
    run(["/arise", *rollback], 0)
    assert all(p.read_bytes() == content for p, content in saved.items())
    run(["/arise", "--pretend", *restore], 0)
    run(["/arise", "--pretend", *remove], 0)
    print("Interrupted removal blocked unsafe plans and restore. Explicit rollback restored the original files.")


if __name__ == "__main__":
    if not __debug__:
        sys.exit("Run without Python optimization so assertions are enabled")
    binary = Path(sys.argv[1]).resolve(strict=True)
    if sys.argv[2:] == ["--schedule"]:
        for smart in (False, True, True, False, False, True):
            with tempfile.TemporaryDirectory(prefix="arise-schedule-") as tmp:
                check_schedule(Path(tmp), binary, smart)
    elif sys.argv[2:] == ["--resources"]:
        with tempfile.TemporaryDirectory(prefix="arise-resources-") as tmp:
            check_resources(Path(tmp), binary)
    elif sys.argv[2:] == ["--compilers"]:
        with tempfile.TemporaryDirectory(prefix="arise-compilers-") as tmp:
            check_compilers(Path(tmp), binary)
    elif sys.argv[2:] == ["--precommit-loss"]:
        with tempfile.TemporaryDirectory(prefix="arise-precommit-") as tmp:
            for finalizing in (False, True):
                directory = Path(tmp) / ("finalizing" if finalizing else "synced")
                directory.mkdir()
                inject = build_interruption_binary(directory, finalizing)
                for usepkg in (False, True):
                    root = directory / ("binary" if usepkg else "source")
                    check_precommit_loss(root, binary, inject, usepkg, finalizing)
    elif sys.argv[2:] == ["--removal-loss"]:
        with tempfile.TemporaryDirectory(prefix="arise-removal-") as tmp:
            check_removal_loss(Path(tmp), binary)
    elif sys.argv[2:] == ["--commit-loss"]:
        with tempfile.TemporaryDirectory(prefix="arise-commit-") as tmp:
            check_commit_loss(Path(tmp), binary)
    elif sys.argv[2:] == ["--worker-loss"]:
        with tempfile.TemporaryDirectory(prefix="arise-worker-") as tmp:
            check_worker_loss(Path(tmp), binary)
    elif sys.argv[2:]:
        sys.exit("Usage: check-parallel-resume.py BINARY [--schedule|--resources|--compilers|--worker-loss|--commit-loss|--precommit-loss|--removal-loss]")
    else:
        with tempfile.TemporaryDirectory(prefix="arise-parallel-") as tmp:
            check(Path(tmp), binary)
