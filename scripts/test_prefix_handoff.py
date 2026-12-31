"""Exercise Arise and a Prefix build of Portage in a temporary directory."""
import argparse
import grp
import hashlib
import json
import os
from pathlib import Path
import pwd
import shutil
import subprocess
import tempfile

EBUILD = '''EAPI=@EAPI@
SLOT=0
KEYWORDS="amd64"
DESCRIPTION="Prefix handoff"
LICENSE="MIT"
S="${WORKDIR}"
src_install() {
	[[ -n $EPREFIX && $EROOT == "$EPREFIX" && $ED == "$D$EPREFIX" ]] || die "bad image"
	export PROBE_CONFIG_VERSION=$PV
	echo "$PV" > probe
	insinto /usr/share/arise
	doins probe
@CONFIG@
}
pkg_preinst() {
	[[ -n $EPREFIX && $(<"$ED/usr/share/arise/probe") == "$PV" ]] || die "bad staging"
	echo "PRE_OK_$PV $MERGE_TYPE [${REPLACING_VERSIONS-unset}]"
}
pkg_postinst() {
	[[ -n $EPREFIX && $(<"$EROOT/usr/share/arise/probe") == "$PV" ]] || die "bad install"
	echo "POST_OK_$PV $MERGE_TYPE [${REPLACING_VERSIONS-unset}]"
}
pkg_config() {
	[[ -n $EPREFIX && $EROOT == "$EPREFIX" && $PV == "$PROBE_CONFIG_VERSION" ]] || die "wrong saved state"
	printf '%s' "$PROBE_CONFIG_VERSION" > "$EROOT/var/tmp/config-result" || die
}
pkg_prerm() {
	echo "PRERM_OK_$PV [${REPLACED_BY_VERSION-unset}]"
}
pkg_postrm() {
	echo "POSTRM_OK_$PV [${REPLACED_BY_VERSION-unset}]"
}
'''


def fixture(prefix, protected_link):
	repo = prefix / "var/db/repos/gentoo"
	config = prefix / "etc/portage"
	profile = repo / "profiles/probe"
	for path in (config, profile, repo / "app-misc/probe", repo / "metadata", repo / "eclass",
			repo / "licenses", prefix / "var/db/pkg", prefix / "var/tmp", prefix / "var/lib/portage",
			prefix / "var/cache/distfiles", prefix / "var/cache/binpkgs"):
		path.mkdir(parents=True, exist_ok=True)
	(config / "make.profile").symlink_to(profile)
	(config / "repos.conf").write_text(f"[gentoo]\nlocation = {repo}\n")
	(config / "make.conf").write_text('ACCEPT_LICENSE="*"\nFEATURES="-userpriv -usersandbox -sandbox '
		'-network-sandbox -pid-sandbox -ipc-sandbox -mount-sandbox -xattr -news -binpkg-request-signature"\n')
	(profile / "make.defaults").write_text('ARCH="amd64"\nCHOST="x86_64-pc-linux-gnu"\nACCEPT_KEYWORDS="amd64"\n')
	(profile / "eapi").write_text("8\n")
	(repo / "profiles/profiles.desc").write_text("amd64 probe stable\n")
	(repo / "profiles/repo_name").write_text("gentoo\n")
	(repo / "profiles/categories").write_text("app-misc\n")
	(repo / "profiles/arch.list").write_text("amd64\n")
	(repo / "metadata/layout.conf").write_text("masters =\nthin-manifests = true\n")
	(repo / "licenses/MIT").write_text("MIT\n")
	config_install = "\tinsinto /etc\n\tnewins probe arise-test.conf" if protected_link else ""
	for version in ("1", "7", "8", "9"):
		ebuild = repo / f"app-misc/probe/probe-{version}.ebuild"
		ebuild.write_text(EBUILD.replace("@CONFIG@", config_install).replace("@EAPI@", "8" if version == "1" else version))


def check_protected_link(prefix, version, counter, result):
	etc = prefix / "etc"
	link = etc / "arise-test.conf"
	if not link.is_symlink() or link.readlink() != Path("arise-managed") or link.read_bytes() != b"local\n":
		raise RuntimeError(f"protected link changed during version {version}")
	pending = etc / f"._cfg{counter:04d}_arise-test.conf"
	if pending.is_symlink() or pending.read_bytes() != (version + "\n").encode():
		raise RuntimeError(f"incorrect pending config {pending}")
	digest = hashlib.md5(pending.read_bytes(), usedforsecurity=False).hexdigest()
	contents = (prefix / f"var/db/pkg/app-misc/probe-{version}/CONTENTS").read_text()
	if not any(line.startswith(f"obj {link} {digest} ") for line in contents.splitlines()):
		raise RuntimeError(f"expected Portage to record {pending.name} at {link}\n{contents}")
	# Portage records the intended path. A strict file check must report
	# precisely that local type change and no other differences.
	if result.returncode != 1 or result.stdout.splitlines() != [f"{link}: expected regular file"]:
		raise RuntimeError(f"unexpected installed check {result.returncode}: {result.stdout}")
	print("Verified protected link and Portage digest for", pending.name)


def exercise(root, arise, portage, protected_link=False):
	prefix = root / "target"
	bin_dir = prefix / "usr/bin"
	env = dict(PATH="/usr/bin:/bin", HOME=str(root), TMPDIR=str(root), LC_ALL="C.UTF-8",
		PORTAGE_USERNAME=pwd.getpwuid(os.getuid()).pw_name, PORTAGE_GRPNAME=grp.getgrgid(os.getgid()).gr_name)

	def run(*cmd):
		result = subprocess.run(cmd, cwd=root, env=env, stdout=subprocess.PIPE, text=True)
		if result.returncode:
			print(result.stdout)
			result.check_returncode()
		return result.stdout

	run("meson", "setup", "build", portage, "--prefix", prefix / "usr", "--sysconfdir", prefix / "etc",
		f"-Deprefix={prefix}", f"-Dportage-datadir={prefix}/usr/share/portage")
	run("meson", "install", "-C", "build", "--destdir", root / "stage")
	(root / "stage" / prefix.relative_to("/")).rename(prefix)
	(prefix / "bin").mkdir(exist_ok=True)
	for shell in ("bash", "sh"):
		(prefix / "bin" / shell).symlink_to("/bin/" + shell)
	[site] = (prefix / "usr").glob("lib*/python*/site-packages/portage")
	env.update(PATH=f"{bin_dir}:/usr/bin:/bin", EPREFIX=str(prefix), PYTHONPATH=str(site.parent))
	fixture(prefix, protected_link)
	if protected_link:
		etc = prefix / "etc"
		(etc / "arise-managed").write_text("local\n")
		(etc / "arise-test.conf").symlink_to("arise-managed")
		with (etc / "portage/make.conf").open("a") as config:
			config.write('CONFIG_PROTECT="/etc"\n')
	paths = run(bin_dir / "portageq", "envvar", "EPREFIX", "EROOT", "PORTAGE_CONFIGROOT", "PKGDIR", "PORTAGE_TMPDIR")
	if list(map(Path, paths.splitlines())) != [prefix, prefix, prefix, prefix / "var/cache/binpkgs", prefix / "var/tmp"]:
		raise RuntimeError(f"unexpected Portage paths {paths!r}")
	if Path(run(arise, "info", "--value", "VDB_PATH").strip()) != prefix / "var/db/pkg":
		raise RuntimeError("unexpected Arise VDB")
	run(bin_dir / "egencache", "--repo=gentoo", "--update")
	run(arise, "index")
	previous = ""
	for counter, version in enumerate(("1", "7", "8", "9")):
		atom = "=app-misc/probe-" + version
		if version != "1":
			run(arise, "-B", atom)
		output = run(bin_dir / "emerge", "-1" if version == "1" else "-K1", atom)
		mode = "binary" if previous else "source"
		expected = [f"PRE_OK_{version} {mode} [{previous}]"]
		if previous:
			expected.extend([f"PRERM_OK_{previous} [{version}]", f"POSTRM_OK_{previous} [{version}]"])
		expected.append(f"POST_OK_{version} {mode} [{previous}]")
		actual = [line for line in output.splitlines() if "_OK_" in line]
		if actual != expected:
			raise RuntimeError(f"wrong hook order or versions for {atom}, expected {expected!r}\n{output}")
		previous = version
		if (prefix / "usr/share/arise/probe").read_text() != version + "\n":
			raise RuntimeError(f"wrong installed payload for {atom}")
		check = (arise, "installed", "--check", "app-misc/probe")
		if protected_link:
			result = subprocess.run(check, cwd=root, env=env, stdout=subprocess.PIPE, text=True)
			check_protected_link(prefix, version, counter, result)
		else:
			run(*check)
		phases = (prefix / f"var/db/pkg/app-misc/probe-{version}/DEFINED_PHASES").read_text().split()
		if set(phases) != {"install", "config", "preinst", "postinst", "prerm", "postrm"}:
			raise RuntimeError(f"unexpected installed phases for {atom} {phases!r}")
		output = run(arise, "config", "app-misc/probe")
		result = prefix / "var/tmp/config-result"
		if not result.exists() or result.read_text() != version:
			raise RuntimeError(f"wrong configuration hook result for {atom}\n{output}")
		print("Verified", atom, "and saved pkg_config")
	for check in ("vdb", "deps", "linkage", "rescue"):
		print(run(arise, "doctor", check).strip())
	# Keep the original ROOT-relative CONTENTS names on the detached copy.
	# The rescue host must see the detached VDB even when the original
	# installation and its Portage configuration are still available.
	mount = root / "detached"
	copy = mount / prefix.relative_to("/")
	shutil.copytree(prefix, copy, symlinks=True)
	detached = dict(env, ROOT=str(mount))
	report = json.loads(subprocess.check_output([arise, "--json", "doctor", "rescue"], env=detached, cwd=root))
	if report["eroot"] != str(copy) or report["vdb_path"] != str(copy / "var/db/pkg"):
		raise RuntimeError(f"wrong mounted target {report}")
	if report["records_read"] != 1 or not report["dependencies_checked"] or report["findings"]:
		raise RuntimeError(f"unexpected detached report {report}")
	(copy / "var/db/pkg").rename(copy / "var/db/pkg.offline")
	result = subprocess.run([arise, "--json", "doctor", "rescue"], env=detached, cwd=root, stdout=subprocess.PIPE)
	report = json.loads(result.stdout)
	if result.returncode != 1 or report["records_read"] != 0 or report["dependencies_checked"] or not any(
			f["area"] == "vdb" and f["subject"] == str(copy / "var/db/pkg") for f in report["findings"]):
		raise RuntimeError(f"lost mounted database went unnoticed {report}")
	print("Verified detached Prefix and missing database detection")
	output = run(bin_dir / "emerge", "--unmerge", "=app-misc/probe-" + previous)
	actual = [line for line in output.splitlines() if "_OK_" in line]
	portage_version = run("python3", "-c", "import portage; print(portage.VERSION)").strip()
	expected = [f"PRERM_OK_{previous} []", f"POSTRM_OK_{previous} []"]
	for path in ("usr/share/arise/probe", f"var/db/pkg/app-misc/probe-{previous}"):
		if (prefix / path).exists():
			raise RuntimeError(f"unmerge left {path}")
	if protected_link and ((etc / "arise-test.conf").readlink() != Path("arise-managed")
			or (etc / "arise-managed").read_text() != "local\n"):
		raise RuntimeError("unmerge changed the local link or its target")
	print("Verified standalone unmerge removed the payload and database entry")
	print(run(arise, "doctor", "vdb").strip())
	# Record a reference-manager divergence from PMS 11.1.2 explicitly.
	# TestPMSPrefixLifecycle requires a defined, empty value from Arise.
	if portage_version == "3.0.82.2" and actual == ["PRERM_OK_9 [unset]", "POSTRM_OK_9 [unset]"]:
		print(f"Portage {portage_version} differs from PMS 11.1.2, observed {actual!r}, expected {expected!r}")
	elif actual != expected:
		raise RuntimeError(f"wrong removal hook versions with Portage {portage_version}\n{output}")


if __name__ == "__main__":
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("arise", type=Path, help="Arise executable")
	parser.add_argument("portage", type=Path, help="trusted, unpacked Portage source tree")
	parser.add_argument("--protected-link", action="store_true", help="check Portage 3.0.82.2 protected symlink records")
	args = parser.parse_args()
	if os.geteuid() == 0:
		parser.error("run as a regular user")
	with tempfile.TemporaryDirectory(prefix="arise-prefix-") as directory:
		exercise(Path(directory).resolve(), args.arise.resolve(strict=True), args.portage.resolve(strict=True), args.protected_link)
