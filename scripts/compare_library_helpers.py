"""Compare the installed Portage and pkgcore dolib.a helpers in a scratch image."""
import argparse
import csv
from pathlib import Path
import subprocess
import sys
import tempfile

CASES = {
	"override": ("ABI=x LIBDIR_x=libx CONF_LIBDIR_OVERRIDE=custom/lib", "libx"),
	"blank": ("ABI=x LIBDIR_x=libx CONF_LIBDIR_OVERRIDE=", "libx"),
	"configured": ("CONF_LIBDIR=libconf", "lib"),
	"fallback": ("DEFAULT_ABI=x LIBDIR_x=libx CONF_LIBDIR=libconf", "lib"),
	"active": ("ABI=a DEFAULT_ABI=x LIBDIR_x=libx LIBDIR_a=liba", "liba"),
	"default": ("ABI=default LIBDIR_default=libd CONF_LIBDIR=libconf", "libd"),
	"unset": ("LIBDIR_default=ignored", "lib"),
	"empty-abi": ("ABI= LIBDIR_=libempty", "libempty"),
	"empty-map": ("ABI=x LIBDIR_x=", "."),
}


def compare(portage, pkgcore, api, inputs):
	helpers = portage / "ebuild-helpers"
	with tempfile.TemporaryDirectory() as directory:
		image = Path(directory) / "image"
		image.mkdir()
		Path(directory, "lib.a").write_text("payload")
		env = dict(PATH=str(helpers) + ":/usr/bin:/bin", PORTAGE_BIN_PATH=str(portage),
			D=str(image), ED=str(image), EAPI=api, __E_DESTTREE="/opt/test",
			PKGCORE_DESTTREE="/opt/test", HELPER_NAME="dolib.a")
		env.update(pair.split("=", 1) for pair in inputs.split())
		subprocess.run([helpers / "dolib.a", "lib.a"], env=env, cwd=directory, check=True)
		path, = image.rglob("lib.a")
		if path.read_text() != "payload":
			raise ValueError("Portage installed unexpected contents")
		actual = path.parent.relative_to(image / "opt/test")
		# Stop before pkgcore sends its destination to the build daemon.
		probe = 'source "$1" && source "$2" && printf "%s" "${OPTIONS[0]}"'
		output = subprocess.check_output(["bash", "--noprofile", "--norc", "-c", probe, "probe",
			pkgcore / "eapi/common.bash", pkgcore / "helpers/0/src_install/dolib.a"],
			env=env, cwd=directory, text=True)
		prefix = '--dest="/opt/test/'
		if not output.startswith(prefix) or not output.endswith('"'):
			raise ValueError(f"unexpected pkgcore destination {output!r}")
		return actual, output[len(prefix):-1] or "."


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("portage", type=Path, help="Portage binary directory containing ebuild-helpers")
	parser.add_argument("pkgcore", type=Path, help="pkgcore ebd directory")
	args = parser.parse_args()
	writer = csv.writer(sys.stdout, delimiter="\t", lineterminator="\n")
	writer.writerow(("EAPI", "Case", "Environment", "PMS", "Portage", "pkgcore"))
	for api in "789":
		for name, (inputs, expected) in CASES.items():
			values = compare(args.portage.resolve(), args.pkgcore.resolve(), api, inputs)
			writer.writerow((api, name, inputs, expected, *values))


if __name__ == "__main__":
	main()
