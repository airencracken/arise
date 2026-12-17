"""Run one transaction sequence on an empty tmpfs guest. Never run on a host."""
from pathlib import Path
import hashlib
import json
import os
import subprocess
import sys

REPO = Path("/var/db/repos/gentoo")
VDB = Path("/var/db/pkg")
WORLD = Path("/var/lib/portage/world")
TRACE = Path("/var/tmp/handoff.trace")
CONFIG = Path("/etc/handoff.conf")
PAYLOAD = Path("/opt/handoff")
CP = "app-misc/handoff"
MOVED = "app-test/moved-handoff"


def write(path, data):
	path.parent.mkdir(parents=True, exist_ok=True)
	path.write_text(data)


def run(*cmd):
	if cmd[0] == "arise":
		cmd = ("/tmp/arise", *cmd[1:])
	result = subprocess.run(cmd, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=90)
	if result.returncode:
		raise RuntimeError(f"{cmd} failed ({result.returncode})\n{result.stdout[-3600:]}")
	return result.stdout


def prepare():
	if os.geteuid() != 0 or not any(line.split()[1:3] == ["/", "tmpfs"] for line in Path("/proc/mounts").read_text().splitlines()):
		raise RuntimeError("empty tmpfs guest required")
	if os.path.lexists(CONFIG) or list(CONFIG.parent.glob("._cfg*_handoff.conf")):
		raise RuntimeError("existing handoff configuration")
	for directory in ("/etc/portage", "/var/db", "/var/lib/portage", "/var/cache", "/opt", "/var/tmp"):
		if Path(directory).is_symlink() or any(Path(directory).iterdir()):
			raise RuntimeError(f"expected empty {directory}")
	for path in (REPO/"eclass", VDB, Path("/var/cache/distfiles"), Path("/var/cache/binpkgs")):
		path.mkdir(parents=True, exist_ok=True)
	write(Path("/opt/.keep"), "")
	write(WORLD, "")
	write(Path("/etc/portage/repos.conf"), f"[gentoo]\nlocation = {REPO}\n")
	write(Path("/etc/portage/make.conf"), '''CLEAN_DELAY=0
ACCEPT_LICENSE="*"
USE="selected"
CONFIG_PROTECT="/etc"
FEATURES="-userpriv -usersandbox -sandbox -network-sandbox -pid-sandbox -ipc-sandbox -mount-sandbox -xattr -news -binpkg-request-signature -strict -preserve-libs"
''')
	profile = REPO/"profiles/probe"
	write(profile/"make.defaults", 'ARCH="amd64"\nCHOST="x86_64-pc-linux-gnu"\nACCEPT_KEYWORDS="amd64"\nIUSE_IMPLICIT="amd64"\n')
	write(profile/"eapi", "8\n")
	Path("/etc/portage/make.profile").symlink_to(profile)
	for key, value in (("profiles/repo_name", "gentoo"), ("profiles/categories", "app-misc\napp-test"),
			("profiles/arch.list", "amd64"), ("profiles/profiles.desc", "amd64 probe stable"),
			("metadata/layout.conf", "masters =\nthin-manifests = true"), ("licenses/MIT", "MIT")):
		write(REPO/key, value+"\n")


def check(got, want, label):
	if got != want:
		raise RuntimeError(f"{label}: got {got!r}, expected {want!r}")


def record(hook, version, value, cp=CP):
	return f"pkg_{hook} {cp}-{version} {CP}-{version} {value}"


def check_trace(expected):
	check(TRACE.read_text().splitlines(), expected, "saved hooks")


def owner(path):
	info = path.lstat()
	return info.st_uid, info.st_gid, path.is_symlink()


def verify_files(db, version, manager, pending):
	data = version + "\n"
	check(CONFIG.is_symlink(), False, "config symlink")
	check(CONFIG.read_text(), "local\n" if pending else data, "protected config")
	if pending:
		check(Path(pending).read_text(), data, "pending config")
	check(sorted(p.name for p in PAYLOAD.iterdir()), ["current", "only-"+version, "payload"], "payload")
	check(os.readlink(PAYLOAD/"current"), "payload", "symlink")
	lines = [line.split() for line in (db/"CONTENTS").read_text().splitlines()]
	check([line[1:-1] for line in lines if line[0] == "sym"],
		[["/opt/handoff/current", "->", "payload"]], "VDB symlink")
	digest = hashlib.md5(data.encode(), usedforsecurity=False).hexdigest()
	objects = [pending if pending and manager == "arise" else str(CONFIG)]
	for name in ("payload", "only-"+version):
		path = PAYLOAD/name
		check(path.read_text(), data, name)
		check(owner(path), (0, 0, False), name)
		objects.append(str(path))
	check(sorted((line[1], line[2]) for line in lines if line[0] == "obj"),
		sorted((path, digest) for path in objects), "VDB object digests")


def verify_install(api, cp, version, manager, pending, expected, pkgcore):
	cpv = cp + "-" + version
	db = VDB/cpv
	check([p for p in VDB.glob("*/*") if p.is_dir()], [db], "installed records")
	check(WORLD.read_text().splitlines(), [cp], "world")
	for key, value in (("CATEGORY", db.parent.name), ("PF", db.name), ("SLOT", "0"),
			("repository", "gentoo"), ("EAPI", api)):
		if manager == "pmerge" and cp == CP and key in ("CATEGORY", "PF"):
			check(os.path.lexists(db/key), False, key)
			continue
		check((db/key).read_text().strip(), value, key)
	if pkgcore:
		check(run("pquery", "-I", "--cpv", cp).strip(), cpv, "pkgcore installed")
		if manager == "pmerge":
			check((db/"PKGMANAGER").read_text().strip(), pkgcore, "writer")
	check(sorted((db/"USE").read_text().split()), ["amd64", "selected"], "USE")
	check(run("portageq", "best_version", "/", cp).strip(), cpv, "Portage best")
	check(run("arise", "installed", "--best", cp).strip(), cpv, "Arise best")
	verify_files(db, version, manager, pending)
	check_trace(expected)


def index(cp, recipe):
	for version in ("1", "2"):
		write(REPO/cp/f"{Path(cp).name}-{version}.ebuild", recipe)
	run("egencache", "--repo=gentoo", "--update")
	run("arise", "index")


def configure(manager, cp, statuses):
	if manager != "pmerge":
		run(manager, "--config" if manager == "emerge" else "config", cp)
		return
	# pkgcore 0.12.51 package_func returns 1 even after calling configure.
	# Preserve this observation. Independently require the exact hook trace.
	proc = subprocess.run(["pconfig", "package", cp], text=True, capture_output=True, timeout=90)
	if proc.returncode not in (0, 1) or proc.stderr.strip() or "configuring..." not in proc.stdout:
		raise RuntimeError(f"pconfig returned {proc.returncode}: {proc.stdout} {proc.stderr}")
	statuses.append(proc.returncode)


def exercise(case):
	first, second, api = case["first"], case["second"], case["eapi"]
	if {first, second} not in ({"arise", "emerge"}, {"arise", "pmerge"}) or api not in ("7", "8", "9"):
		raise ValueError("unknown manager pair or EAPI")
	print("CASE", api, first, flush=True)
	prepare()
	import portage
	pkgcore = run("pmerge", "--version").strip() if "pmerge" in (first, second) else ""
	statuses = []
	index(CP, case["ebuild"])
	expected = []
	old = ""
	for i, (manager, peer, version) in enumerate(((first, second, "1"), (second, first, "2"), (first, second, "1"))):
		run(manager, "="+CP+"-"+version)
		replacing = "[unset]" if manager == "pmerge" and not old else f"[{old}]"
		expected.append(record("preinst", version, replacing))
		if old:
			expected.extend(record(hook, old, f"[{version}]") for hook in ("prerm", "postrm"))
		expected.append(record("postinst", version, replacing))
		check_trace(expected)
		configure(peer, CP, statuses)
		expected.append(record("config", version, "config"))
		pending = f"/etc/._cfg{i-1:04d}_handoff.conf" if i else None
		verify_install(api, CP, version, manager, pending, expected, pkgcore)
		if not old:
			write(CONFIG, "local\n")
		old = version

	(REPO/CP).rename("/tmp/old-handoff")
	write(REPO/"profiles/updates/1Q-2026", case["profiles/updates/1Q-2026"])
	index(MOVED, case["ebuild"])
	if second == "emerge":
		run("emerge", "--package-moves=y", "--config", MOVED)
	else:
		run("arise", "maintain", "moveinst", "--fix")
		run("arise", "maintain", "world", "--fix")
		configure(second, MOVED, statuses)
	expected.append(record("config", "1", "config", MOVED))
	check_trace(expected)
	configure(first, MOVED, statuses)
	expected.append(record("config", "1", "config", MOVED))
	if second == "arise":
		run("arise", "--pretend", "unmerge", MOVED)
	verify_install(api, MOVED, "1", first, pending, expected, pkgcore)
	run(second, "--unmerge" if second != "arise" else "unmerge", MOVED)
	value = "[unset]" if second != "arise" else "[]"
	expected.extend(record(hook, "1", value, MOVED) for hook in ("prerm", "postrm"))
	check_trace(expected)
	check([p for p in VDB.glob("*/*") if p.is_dir()], [], "unmerge VDB")
	check(list(PAYLOAD.glob("*")), [], "unmerge files")
	check(PAYLOAD.is_symlink(), False, "unmerge directory")
	check(CONFIG.read_text(), "local\n", "unmerge config")
	check(CONFIG.is_symlink(), False, "unmerge config symlink")
	world = WORLD.read_text().splitlines()
	check(world, [MOVED] if second == "arise" else [], "world after unmerge")
	if world:
		run("arise", "deselect", MOVED)
	check(WORLD.read_text().splitlines(), [], "final world")
	check_trace(expected)
	result = dict(eapi=api, first=first, second=second, hooks=len(expected),
		portage=portage.VERSION, world_after_unmerge=world, replaced_by_version=value,
		pending_after_unmerge=sorted(p.name for p in CONFIG.parent.glob("._cfg*_handoff.conf")))
	if pkgcore:
		result.update(pkgcore=pkgcore, pconfig_status=statuses, mover="arise",
			first_replacing_versions="[unset]" if first == "pmerge" else "[]")
	print("HANDOFF", json.dumps(result), flush=True)


def collect(lines, peer="emerge"):
	rows = [json.loads(line.removeprefix("HANDOFF ")) for line in lines if line.startswith("HANDOFF ")]
	pairs = [(api, first, second) for api in ("7", "8", "9")
		for first, second in (("arise", peer), (peer, "arise"))]
	check(sorted((r["eapi"], r["first"], r["second"]) for r in rows), pairs, "handoff coverage")
	check(len({r["portage"] for r in rows}), 1, "Portage versions")
	if peer == "pmerge":
		check(len({r["pkgcore"] for r in rows}), 1, "pkgcore versions")
		for row in rows:
			check(len(row["pconfig_status"]), 3 if row["first"] == "arise" else 2, "pconfig count")
	for row in rows:
		check(row["hooks"], 17, "hook count")
	return sorted(rows, key=lambda r: (r["eapi"], r["first"]))


if __name__ == "__main__" and sys.argv[1:] in (["--collect"], ["--collect-pkgcore"]):
	print(json.dumps(collect(sys.stdin, "pmerge" if sys.argv[1] == "--collect-pkgcore" else "emerge"), indent="\t"))
elif __name__ == "__main__":
	exercise(json.loads(Path("handoff.jsonl").read_text().splitlines()[int(sys.argv[1])]))
