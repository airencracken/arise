"""Exercise a standalone Arise on read-only media and across executable loss."""
import argparse
import json
from pathlib import Path
import runpy
import shutil
import subprocess
import tempfile

lab = runpy.run_path(str(Path(__file__).with_name("check-parallel-resume.py")))


def detached_runner(binary, target):
	"""Return a CLI runner with only the static binary and a mounted target."""
	base = [
		"bwrap", "--unshare-all", "--die-with-parent", "--new-session", "--clearenv",
		"--dev", "/dev", "--proc", "/proc", "--ro-bind", str(target), "/mnt/target",
		"--ro-bind", str(binary), "/media/Rescue kit/arise", "--remount-ro", "/",
		"--setenv", "PATH", "/empty", "--setenv", "ROOT", "/mnt/target",
		"--chdir", "/", "--", "/media/Rescue kit/arise",
		"--vdb-dir", "/mnt/target/var/db/pkg",
	]

	def run(args, expected=0):
		result = subprocess.run(base + args, stdin=subprocess.DEVNULL, capture_output=True,
			text=True, timeout=30)
		if result.returncode != expected:
			raise RuntimeError(f"{args} expected exit {expected}, got {result.returncode}\n"
				f"{result.stdout}\n{result.stderr}")
		return result.stdout

	return run


def installed(target, cpv, slot):
	record = target / "var/db/pkg" / cpv
	record.mkdir(parents=True)
	for name, value in {"repository": "gentoo", "SLOT": slot, "EAPI": "8", "CONTENTS": "dir /usr/bin"}.items():
		(record / name).write_text(value + "\n")


def check_detached(binary, target):
	cpv = "dev-lang/python-3.13.1"
	installed(target, cpv, "3.13")
	run = detached_runner(binary, target)
	launcher = target / "usr/bin/python3.13"
	for state in ("missing", "dangling", "present"):
		if state == "dangling":
			launcher.parent.mkdir(parents=True)
			launcher.symlink_to("missing-interpreter")
		elif state == "present":
			# Only the target changes. Ignoring ROOT would still report a missing
			# interpreter. No shell or actual interpreter is needed for inspection.
			launcher.unlink()
			launcher.write_text("#!/bin/sh\nexit 42\n")
			launcher.chmod(0o755)
		missing = state != "present"
		report = json.loads(run(["--json", "doctor", "rescue"], expected=int(missing)))
		if (report.get("schema") != 1 or report.get("records_read") != 1
				or not report.get("dependencies_checked")):
			raise RuntimeError(report)
		findings = report["findings"]
		if len(findings) != int(missing) or any(
				f["area"] != "python" or f["subject"] != cpv or "python3.13" not in f["problem"]
				for f in findings):
			raise RuntimeError(report)
		print(f"PASS read-only rescue with {state} Python launcher")


# Simulate removal by the operator while a phase starts. The recipe itself
# needs no permission to alter the launcher. Always enter the real sandbox.
SANDBOX = r'''#!/bin/bash
kit="/root/Rescue kit"
if [[ $___ARISE_PHASE == src_prepare && -e $kit/armed ]]; then
	mv "$kit/armed" "$kit/triggered" || exit 1
	if [[ -e $kit/decoy ]]; then
		mv "$kit/decoy" "$kit/arise" || exit 1
	else
		unlink "$kit/arise" || exit 1
	fi
fi
real=$(PATH=/usr/sbin:/usr/bin:/sbin:/bin command -v sandbox) || exit 1
exec "$real" "$@"
'''


def standalone_runner(binary, root):
	"""Run CLI commands in a disposable Gentoo fixture, optionally losing the launch path."""
	run = lab["isolated_runner"](root, None)
	kit = root / "root/Rescue kit"
	kit.mkdir(mode=0o700)
	wrapper = kit / "tools/sandbox"
	wrapper.parent.mkdir()
	wrapper.write_text(SANDBOX)
	wrapper.chmod(0o755)
	exe = kit / "arise"

	def launch(args, expected=0, *, loss=None):
		if loss not in (None, "replace", "unlink"):
			raise ValueError(loss)
		# A previous command may have failed before the hook ran.
		triggered = kit / "triggered"
		decoy = kit / "decoy"
		armed = kit / "armed"
		for path in (exe, triggered, decoy, armed):
			path.unlink(missing_ok=True)
		shutil.copyfile(binary, exe)
		exe.chmod(0o755)
		if loss:
			armed.touch()
		if loss == "replace":
			decoy.write_text("#!/bin/sh\nexit 42\n")
			decoy.chmod(0o755)
		path = "PATH=/root/Rescue kit/tools:/usr/sbin:/usr/bin:/sbin:/bin"
		output = run(["/usr/bin/env", path, "/root/Rescue kit/arise", *args], expected)
		if loss and (not triggered.exists() or exe.exists() != (loss == "replace") or decoy.exists()):
			raise RuntimeError(f"launcher {loss} did not occur during src_prepare")
		return output

	return launch


# Read the atom at runtime to avoid static answers. A later worker must
# still launch the original helper after the first worker loses its path.
PROBE = r'''EAPI=8
DESCRIPTION="Standalone version query probe"
HOMEPAGE="https://example.org"
LICENSE="MIT"
KEYWORDS="amd64"
SLOT="0"
S="${WORKDIR}"
src_prepare() {
	default
	local atom
	[[ ! -e /arise && ! -x $(type -P arise) ]] || die "unexpected installed Arise: $(type -P arise)"
	atom=$(</query-atom)
	has_version -b "=$atom-1.20*" && die "accepted absent version"
	[[ $? == 1 ]] || die "query failed"
	has_version -b "=$atom-1.19*" || die "lost installed version"
}
src_install() {
	local atom selected
	atom=$(</query-atom)
	selected=$(best_version -b "$atom") || die "second worker query failed"
	printf '%s\n' "$selected" > "$PN" || die
	insinto /opt/rescue
	doins "$PN"
}
'''


def check_workers(binary, root):
	lab["prepare"](root)
	run = standalone_runner(binary, root)
	repo = root / "var/db/repos/gentoo"
	for action in ("replace", "unlink"):
		lab["write"](repo / f"app-misc/{action}/{action}-1.ebuild", PROBE)
	atom = "dev-build/automake"
	cpv = atom + "-1.19"
	(root / "query-atom").write_text(atom + "\n")
	installed(root, cpv, "1.19")
	run(["index"])
	for action in ("replace", "unlink"):
		run(["install", f"app-misc/{action}"], loss=action)
		if ((root / "opt/rescue" / action).read_text() != cpv + "\n"
				or not (root / f"var/db/pkg/app-misc/{action}-1/CONTENTS").is_file()):
			raise RuntimeError(f"incomplete {action} rehearsal")
		print(f"PASS dynamic queries in src_prepare and src_install ({action})")


if __name__ == "__main__":
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("binary", type=Path)
	parser.add_argument("--detached-only", action="store_true", help="omit Gentoo build phases")
	args = parser.parse_args()
	binary = args.binary.resolve(strict=True)
	with tempfile.TemporaryDirectory(prefix="arise-standalone-") as tmp:
		check_detached(binary, Path(tmp) / "target")
		if not args.detached_only:
			check_workers(binary, Path(tmp) / "build")
