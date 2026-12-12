#!/usr/bin/env python3
"""Exercise actual CLI checkpoints on a disposable Gentoo root. Requires bwrap."""
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

ATOMS = ["app-misc/" + name for name in ("alpha", "bravo", "charlie", "delta", "echo", "foxtrot")]
EBUILD = r'''EAPI=8
DESCRIPTION="Parallel checkpoint fixture"
HOMEPAGE="https://example.org"
LICENSE="MIT"
KEYWORDS="amd64"
SLOT="0"
S="${WORKDIR}"
src_compile() {
	if [[ -e /hold-${PN} ]]; then sleep 45; fi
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
for ((n=0;n<600;n++)); do
	if [[ -e "/var/db/pkg/$first-1/CONTENTS" ]]; then
		sleep 0.3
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


def prepare(root):
    for name in ("tmp", "root", "var/tmp", "var/db/pkg", "var/log", "var/cache/distfiles", "etc/env.d"):
        (root / name).mkdir(parents=True)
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


def check(root, binary):
    prepare(root)
    base = ["bwrap", "--unshare-all", "--uid", "0", "--gid", "0", "--die-with-parent",
            "--new-session", "--clearenv", "--bind", str(root), "/", "--dev", "/dev",
            "--proc", "/proc", "--tmpfs", "/dev/shm", "--ro-bind", str(binary), "/arise",
            "--chdir", "/root"]
    for path in ("/usr", "/bin", "/lib", "/lib64", "/sbin"):
        base.extend(["--ro-bind", path, path])
    for key, value in dict(PATH="/usr/sbin:/usr/bin:/sbin:/bin", SHELL="/bin/bash",
                           HOME="/root", USER="root", LOGNAME="root", LANG="C", NOCOLOR="true").items():
        base.extend(["--setenv", key, value])

    def run(args, expected):
        result = subprocess.run(base + args, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                                text=True, timeout=120)
        if result.returncode != expected:
            raise RuntimeError(f"expected exit {expected}, got {result.returncode}\n{result.stdout}")
        return result.stdout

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
            output = run(["/bin/bash", "-c", SIGNAL, "interrupt", ATOMS[i], *args], 130)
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


if __name__ == "__main__":
    if not __debug__:
        sys.exit("Run without Python optimization so assertions are enabled")
    with tempfile.TemporaryDirectory(prefix="arise-parallel-") as tmp:
        check(Path(tmp), Path(sys.argv[1]).resolve(strict=True))
