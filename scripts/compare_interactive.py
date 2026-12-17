"""Check pretend output for interactive packages without starting a build."""
import argparse
from pathlib import Path
import re
import tempfile

from compare_phase_order import prepare, run


def marker(output, api, use):
	actions = re.findall(r"^\s*\[ebuild ([^\]]+)\]\s+([^:\s]+)(.*)$", output, re.M)
	if len(actions) == 1:
		flags, cpv, details = actions[0]
		if "N" in flags and cpv == f"app-misc/tool-{api}" and f'USE="{use}"' in details:
			return "I" if "I" in flags else "-"
	raise ValueError(f"unexpected pretend output for EAPI {api}, USE={use}\n{output}")


def compare(binary, use, properties):
	with tempfile.TemporaryDirectory(prefix="interactive-") as directory:
		root = Path(directory)
		env = prepare(root)
		with (root / "etc/portage/make.conf").open("a") as config:
			config.write(f'USE="{use}"\n')
		for api in "789":
			ebuild = Path(env["PORTDIR"]) / f"app-misc/tool/tool-{api}.ebuild"
			with ebuild.open("a") as recipe:
				recipe.write(f'IUSE="cdinstall"\nPROPERTIES="{properties}"\n')
		commands = (
			[binary, "--db", root / "db", "--vdb-dir", root / "var/db/pkg"],
			["emerge", "--color=n", "--autounmask=n", "--usepkg=n", "--package-moves=n"],
			["pmerge", "--config", root / "etc/portage", "--color", "false"],
		)
		run([*commands[0], "index"], env)
		for api in "789":
			outputs = [run([*cmd, "-pv", f"=app-misc/tool-{api}"], env) for cmd in commands]
			yield [api, use, properties, *(marker(text, api, use) for text in outputs)]


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("arise", type=Path)
	args = parser.parse_args()
	conditional = "cdinstall? ( interactive )"
	print("EAPI", "USE", "PROPERTIES", "arise", "emerge", "pmerge", sep="\t")
	for use, properties in (("-cdinstall", ""), ("-cdinstall", conditional),
			("cdinstall", conditional), ("-cdinstall", "interactive")):
		for row in compare(args.arise.resolve(), use, properties):
			print(*row, sep="\t")


if __name__ == "__main__":
	main()
