"""Compare pinned Gentooling phase fixtures through ebuild and pebuild."""
import argparse
import grp
import json
import os
from pathlib import Path
import pwd
import re
import subprocess
import sys
import tempfile


def write(path, text):
	path.parent.mkdir(exist_ok=True, parents=True)
	path.write_text(text)


def prepare(root, case, tool, local_group, *, package="state-probe", features=""):
	if package not in ("state-probe", "probe"):
		raise ValueError(package)
	conf = root / "etc/portage"
	repo = root / "gentoo"
	profile = repo / "profiles/leaf"
	ebuild = repo / "app-misc" / package / f"{package}-1.ebuild"
	write(conf / "repos.conf", f"[DEFAULT]\nmain-repo = gentoo\n[gentoo]\nlocation = {repo}\n")
	write(conf / "make.conf", f'''CHOST="x86_64-pc-linux-gnu"
ACCEPT_KEYWORDS="amd64"
ACCEPT_LICENSE="*"
PORTAGE_TMPDIR="{root}/tmp"
DISTDIR="{root}/distfiles"
PKGDIR="{root}/packages"
FEATURES="{features} -sandbox -usersandbox -network-sandbox -ipc-sandbox -pid-sandbox -userpriv -userfetch -strict -distlocks -news"
''')
	write(repo / "metadata/layout.conf", "masters =\nuse-manifests = false\nprofile-formats = portage-2\n")
	write(repo / "profiles/repo_name", "gentoo\n")
	write(repo / "profiles/categories", "app-misc\n")
	write(repo / "profiles/arch.list", "amd64\n")
	write(repo / "licenses/MIT", "fixture\n")
	write(profile / "eapi", case["profile_eapi"] + "\n")
	write(profile / "make.defaults", 'ARCH="amd64"\nUSE_EXPAND_UNPREFIXED="ARCH"\nUSE_EXPAND_IMPLICIT="ARCH"\nUSE_EXPAND_VALUES_ARCH="amd64"\n' + case["defaults"])
	(conf / "make.profile").symlink_to(profile)
	write(ebuild, case["ebuild"])
	for name, body in case.get("eclasses", {}).items():
		if not re.fullmatch("[a-z]+", name):
			raise ValueError(name)
		write(repo / "eclass" / (name + ".eclass"), body)
	for path in ("distfiles", "tmp", "packages", "var/db/pkg", "var/cache", "var/lib/portage"):
		(root / path).mkdir(parents=True, exist_ok=True)
	env = dict(PATH="/usr/bin:/bin", PORTAGE_CONFIGROOT=str(root), ROOT=str(root),
		PORTAGE_TMPDIR=str(root / "tmp"), HOME=str(root), LANG="C", PYTHONDONTWRITEBYTECODE="1",
		PORTAGE_USERNAME=pwd.getpwuid(os.getuid()).pw_name, PORTAGE_GRPNAME=grp.getgrgid(os.getgid()).gr_name)
	if tool == "ebuild":
		cmd = [tool, "--skip-manifest", str(ebuild)]
	else:
		cmd = [tool, "--config", str(conf), "--color=false", str(ebuild)]
		if local_group:
			# Match PORTAGE_GRPNAME in this subprocess only. pkgcore
			# otherwise requires membership in the system portage group.
			cmd = [sys.executable, "-I", "-B", "-u", "-c",
				"import os,sys,pkgcore.os_data as data; data.portage_gid=os.getgid(); "
				"sys.argv.pop(0); from pkgcore.scripts import main; sys.exit(main())", *cmd]
	return cmd, env


def probe(root, case, tool, local_group, *, package="state-probe"):
	cmd, env = prepare(root, case, tool, local_group, package=package)
	r = subprocess.run([*cmd, "install"], env=env, cwd=root, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=60)
	return r.returncode, r.stdout


PHASES = ["pkg_setup", "src_unpack", "src_prepare", "src_configure", "src_compile", "src_install"]
MODULE = "github.com/airencracken/gentooling"


def observation(code, log):
	text = re.sub(r"\x1b\[[0-9;]*m", "", log)
	phases = re.findall(r"^PMS_ENV_PHASE (\w+)$", text, re.M)
	markers = [line for line in text.splitlines() if line.startswith("PMS_ENV_")]
	if code == 0 and markers == ["PMS_ENV_PHASE " + name for name in PHASES] + ["PMS_ENV_OK"]:
		return dict(exit=code, result="pass")
	# pebuild can return zero after die. Only classify an explicit probe
	# assertion. Missing markers or setup errors alone are inconclusive.
	match = re.search(r"ERROR: app-misc/state-probe-1[^\n]*\n\s*\*\s+([^\n]+)", text)
	if not match or not match[1].startswith(("ordinary ", "empty ", "unset ", "forbidden ", "profile ",
			"phase name ", "package identity ", "identity ", "root export ", "initial ECLASS", "final ECLASS",
			"inheritance ", "magic export ", "outer", "inner", "ECLASS exported", "doins ", "image export")):
		raise ValueError(f"unclassified exit {code} with phases {phases}: {text[-1500:]}")
	return dict(exit=code, result=match[1].strip())


def main():
	import pkgcore
	import portage

	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--local-group", action="store_true", help="use the caller's GID for temporary pkgcore build directories")
	args = parser.parse_args()
	if os.geteuid() == 0:
		parser.error("run the phase comparison as an unprivileged user")
	version = subprocess.check_output(["go", "list", "-m", "-f", "{{.Version}}", MODULE], text=True).strip()
	fixtures = subprocess.check_output(["go", "run", MODULE + "/cmd/pmsenv"], text=True)
	events = subprocess.check_output(["go", "test", "-count=1", "-json", "./internal/phaseproto",
		"-run", "^TestPMSEnvironmentCorpus$"], text=True)
	passed = {e["Test"] for e in map(json.loads, events.splitlines()) if e["Action"] == "pass" and "Test" in e}
	rows = []
	for case in map(json.loads, fixtures.splitlines()):
		key = case["eapi"] + "/" + case["name"]
		if not all(f"TestPMSEnvironmentCorpus/{key}/{mode}" in passed for mode in ("batch", "split")):
			raise ValueError(f"missing Arise evidence for {key}")
		row = dict(eapi=case["eapi"], profile=case["profile_eapi"], name=case["name"], arise="pass")
		for tool in ("ebuild", "pebuild"):
			with tempfile.TemporaryDirectory() as d:
				code, log = probe(Path(d), case, tool, args.local_group)
				row[tool] = observation(code, log)
		rows.append(row)
	if len({(r["eapi"], r["name"]) for r in rows}) != 24 or len(rows) != 24:
		raise ValueError("incomplete environment comparison")
	print(json.dumps(dict(gentooling=version, portage=portage.VERSION, pkgcore=pkgcore.__version__,
		local_group=args.local_group, rows=rows), indent=2))


if __name__ == "__main__":
	main()
