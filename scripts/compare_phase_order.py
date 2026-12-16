"""Compare a dependency listed in both RDEPEND and PDEPEND in an empty ROOT."""
import argparse
import os
from pathlib import Path
import re
import subprocess
import tempfile

from test_prefix_handoff import fixture


def prepare(root):
	fixture(root, False)
	repo = root / "var/db/repos/gentoo"
	(root / "var/lib/portage/world").touch()
	with (root / "etc/portage/make.conf").open("a") as config:
		config.write(f'ROOT="{root}"\nPORTAGE_TMPDIR="{root}/var/tmp"\n')
	for name in ("tool", "client"):
		directory = repo / "app-misc" / name
		directory.mkdir()
		for api in ("7", "8", "9"):
			body = f'EAPI={api}\nSLOT=0\nKEYWORDS="amd64"\nLICENSE="MIT"\nDESCRIPTION="Ordering fixture"\n'
			if name == "client":
				body += f'RDEPEND="=app-misc/tool-{api}"\nPDEPEND="=app-misc/tool-{api}"\n'
			(directory / f"{name}-{api}.ebuild").write_text(body)
	return dict(os.environ, ROOT=str(root), SYSROOT=str(root), EPREFIX="", HOME=str(root),
		PORTDIR=str(repo), PORTAGE_CONFIGROOT=str(root), PORTAGE_TMPDIR=str(root / "var/tmp"),
		DISTDIR=str(root / "var/cache/distfiles"), PKGDIR=str(root / "var/cache/binpkgs"),
		XDG_CACHE_HOME=str(root / "var/cache"), NOCOLOR="true")


def run(command, env):
	proc = subprocess.run(command, env=env, text=True, stdout=subprocess.PIPE,
		stderr=subprocess.STDOUT, timeout=60)
	if proc.returncode:
		raise SystemExit(f"{command} failed ({proc.returncode})\n{proc.stdout}")
	return proc.stdout


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("arise", type=Path)
	args = parser.parse_args()
	with tempfile.TemporaryDirectory(prefix="arise-order-") as tmp:
		root = Path(tmp)
		env = prepare(root)
		commands = {
			"arise": [args.arise.resolve(), "--db", root / "db", "--vdb-dir", root / "var/db/pkg"],
			"emerge": ["emerge", "--color=n", "--autounmask=n", "--usepkg=n", "--package-moves=n"],
			"pmerge": ["pmerge", "--config", root / "etc/portage", "--color", "false"],
		}
		run([*commands["arise"], "index"], env)
		for api in ("7", "8", "9"):
			expected = [f"app-misc/tool-{api}", f"app-misc/client-{api}"]
			for label, command in commands.items():
				output = run([*command, "-p", "=" + expected[1]], env)
				order = re.findall(r"^\s*\[ebuild[^\]]*\]\s+([^:\s]+)", output, re.M)
				if order != expected:
					raise SystemExit(f"EAPI {api} {label} expected {expected}, got {order}\n{output}")
				print(f"EAPI {api} {label} planned {' then '.join(order)}")


if __name__ == "__main__":
	main()
