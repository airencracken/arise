"""Capture private Gentoo package metadata and replay Arise's read-only checks."""
import argparse
import contextlib
import hashlib
import json
import os
from pathlib import Path
import shutil
import stat
import subprocess
import tempfile

# Only installed metadata. Never traverse arbitrary package files, saved
# environments, shell code, configuration, or paths listed in CONTENTS.
FIELDS = frozenset("""
CATEGORY PF SLOT EAPI repository CONTENTS USE IUSE IUSE_EFFECTIVE REQUIRED_USE
DEPEND RDEPEND PDEPEND BDEPEND IDEPEND DEFINED_PHASES INHERITED BUILD_TIME
BUILD_ID COUNTER ARISE_PHASE_ENV_ABI
""".split())
VDB = Path("var/db/pkg")
WORLD = Path("var/lib/portage")


@contextlib.contextmanager
def directory(parent, name):
	fd = os.open(name, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=parent)
	try:
		yield fd
	finally:
		os.close(fd)


def subdirs(fd):
	with os.scandir(fd) as entries:
		for item in entries:
			if item.is_symlink():
				raise ValueError(f"refusing linked VDB entry {item.name!r}")
			if item.is_dir(follow_symlinks=False):
				yield item.name


def read_field(fd, name):
	# O_NONBLOCK also avoids hanging on a FIFO in a damaged database.
	if not stat.S_ISREG(os.stat(name, dir_fd=fd, follow_symlinks=False).st_mode):
		raise ValueError(f"expected a regular file for {name!r}")
	stream = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=fd)
	try:
		if not stat.S_ISREG(os.fstat(stream).st_mode):
			raise ValueError(f"expected a regular file for {name!r}")
		with os.fdopen(stream, "rb", closefd=False) as f:
			return f.read()
	finally:
		os.close(stream)


def inventory(root, dest=None):
	files = {}

	def record(fd, prefix, name):
		data = read_field(fd, name)
		path = prefix / name
		files[str(path)] = hashlib.sha256(data).hexdigest()
		if dest is not None:
			with (dest / path).open("xb") as out:
				out.write(data)

	with directory(None, root) as base, directory(base, "var") as var:
		with directory(var, "db") as db, directory(db, "pkg") as vdb:
			for category in subdirs(vdb):
				with directory(vdb, category) as cat:
					for package in subdirs(cat):
						prefix = VDB / category / package
						if dest is not None:
							(dest / prefix).mkdir(parents=True)
						with directory(cat, package) as pkg:
							names = set(os.listdir(pkg))
							if "CONTENTS" not in names:
								raise ValueError(f"incomplete installed record {prefix}")
							for name in FIELDS.intersection(names):
								record(pkg, prefix, name)
		if not files:
			raise ValueError("empty installed database")
		with directory(var, "lib") as lib, directory(lib, "portage") as portage:
			names = set(os.listdir(portage))
			for name in ("world", "world_sets"):
				if name in names:
					record(portage, WORLD, name)
	return files


def diagnose(binary, root, check):
	vdb = root / VDB
	cmd = [binary, "--json", "--vdb-dir", vdb, "doctor", check]
	run = subprocess.run(cmd, stdout=subprocess.PIPE, env={
		"PATH": os.defpath, "ROOT": str(root), "EPREFIX": "", "LC_ALL": "C",
	})
	if run.returncode not in (0, 1):
		raise ValueError(f"doctor {check} failed with status {run.returncode}")
	report = json.loads(run.stdout)
	if (not isinstance(report, dict) or report.get("schema") != 1
			or not isinstance(report.get("findings"), list) or not report.get("records_read")
			or run.returncode != int(bool(report["findings"]))):
		raise ValueError(f"invalid doctor {check} report or exit status")
	if check == "vdb":
		for finding in report["findings"]:
			finding["path"] = str(Path(finding["path"]).relative_to(vdb))
	return report


def reports(binary, root, files):
	result = {name: diagnose(binary, root, name) for name in ("vdb", "deps")}
	expected = sum(name.endswith("/CONTENTS") for name in files)
	if any(report["records_read"] != expected for report in result.values()):
		raise ValueError(f"doctor record count differs from {expected} captured packages")
	return result


def replay(binary, lab):
	manifest = json.loads((lab / "manifest.json").read_text())
	root = lab / "root"
	if manifest["schema"] != 1 or inventory(root) != manifest["sha256"]:
		raise ValueError("captured package state has changed")
	result = reports(binary, root, manifest["sha256"])
	if result != manifest["reports"]:
		raise ValueError("doctor results differ from the original capture")
	return result


def capture(binary, source, parent):
	source = source.resolve(strict=True)
	parent = parent.resolve(strict=True)
	if any(parent.is_relative_to(source / path) for path in (VDB, WORLD)):
		raise ValueError("keep the lab outside the source database and selections")
	lab = Path(tempfile.mkdtemp(prefix="rescue-", dir=parent))
	try:
		(lab / ".gitignore").write_text("*\n")
		root = lab / "root"
		(root / WORLD).mkdir(parents=True)
		files = inventory(source, root)
		baseline = reports(binary, source, files)
		if files != inventory(source):
			raise ValueError("package state changed during capture, retry when idle")
		manifest = {"schema": 1, "sha256": files, "reports": baseline}
		(lab / "manifest.json").write_text(json.dumps(manifest, sort_keys=True) + "\n")
		replay(binary, lab)
		return lab, baseline
	except BaseException:
		shutil.rmtree(lab)
		raise


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--arise", default="arise", help="trusted Arise executable")
	commands = parser.add_subparsers(dest="command", required=True)
	create = commands.add_parser("capture", help="create a new private lab in an existing directory")
	create.add_argument("parent", type=Path)
	create.add_argument("--root", default=Path("/"), type=Path)
	commands.add_parser("replay", help="verify a capture without consulting the original root").add_argument("lab", type=Path)
	args = parser.parse_args()
	try:
		if args.command == "capture":
			lab, result = capture(args.arise, args.root, args.parent)
		else:
			lab = args.lab.resolve(strict=True)
			result = replay(args.arise, lab)
	except (OSError, ValueError, KeyError, TypeError) as exc:
		parser.exit(1, f"rescue lab: {exc}\n")
	deps = result["deps"]
	print(f"Matched {deps['records_read']} installed records and {len(deps['findings'])} dependency findings.")
	print(lab)


if __name__ == "__main__":
	main()
