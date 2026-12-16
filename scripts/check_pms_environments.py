"""Run the same phase checks in Gentoo stage3 roots, on the host or with a specific Bash."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

from check_compatibility import EAPIS, worker_cases

ROOT = Path(__file__).resolve().parents[1]
LEVEL = {"7": "4.2", "8": "5.0", "9": "5.3"}
TESTS = {
	"TestPMS" + name for name in (
		"Shell", "WorkerStartup", "MultilineState", "PackageState", "MetadataInheritance", "EclassExports",
		"MagicEclassVariables", "ProfilePhaseEnvironment", "ProfileRestoredEnvironment", "LifecycleEnvironment",
		"ListSemantics", "UseAndListHelpers", "UseQueryDomain", "VersionSemantics", "VersionNamespace",
		"DefaultPrepare", "VersionHelpers", "BuildEnvironment", "SystemCommands", "Unpack", "UnpackBehavior",
		"InstallDocs", "DebugCommands", "DebugOutput", "Edo", "Output", "NonfatalInvocation",
		"BannedCommands", "Pipeline", "ErrorCommands", "ExternalCommands", "InstallFailures", "InstallCommands", "Staging",
	)
}


def check_output(command, env=None):
	result = subprocess.run(command, text=True, env=env, stdout=subprocess.PIPE)
	if result.returncode:
		sys.stderr.write(result.stdout)
		raise RuntimeError(f"{command[-1]} exited {result.returncode}")
	return result.stdout.strip()


def verify_cases(output, apis):
	required = {case for api in apis for case in worker_cases(api) if case.partition("/")[0] in TESTS}
	if {case.partition("/")[0] for case in required} != TESTS:
		raise ValueError("worker matrix is missing a test group")
	passed = set(re.findall(r"^\s*--- PASS: (\S+)", output, re.M))
	missing = required - passed
	if missing or re.search(r"^\s*--- (SKIP|FAIL):", output, re.M):
		raise ValueError(f"skipped, failed or missing worker cases {sorted(missing)}")
	return len(required)


def compare_flags(portage, arise):
	expected, actual = set(portage.split()), set(arise.split())
	if actual != expected:
		raise ValueError(f"USE mismatch, missing {sorted(expected - actual)}, extra {sorted(actual - expected)}")
	return len(actual)


def check_worker(run, tools, apis):
	pattern = "^(" + "|".join(sorted(TESTS)) + ")$/^(" + "|".join(apis) + ")$"
	output = run(str(tools / "phase.test"), "-test.run", pattern, "-test.v", "-test.timeout=3m")
	print(f"  {verify_cases(output, apis)} required worker cases passed")


def check_shell(tools, api, shell):
	if api is not None and api not in LEVEL:
		raise ValueError(f"unsupported EAPI {api}")
	with tempfile.TemporaryDirectory() as home:
		# Workers locate bash by name. Never inherit unrelated caller settings.
		(Path(home) / "bash").symlink_to(Path(shell).resolve(strict=True))
		env = {"HOME": home, "PATH": f"{home}:/usr/bin:/bin", "LC_ALL": "C"}
		def run(*args):
			return check_output(args, env)
		version = run("bash", "--noprofile", "--norc", "-c", 'printf "%s" "$BASH_VERSION"')
		level = "4.1" if api is None else LEVEL[api]
		if not version.startswith(level + "."):
			raise ValueError(f"expected Bash {level}, got {version}")
		count = 0 if api is None else EAPIS.index(api) + 1
		if count:
			supported = EAPIS[:count]
			print(f"EAPIs {', '.join(supported)} with Bash {version}")
			check_worker(run, tools, supported)
		for newer in EAPIS[count:]:
			case = f"TestPMSShell/{newer}/version"
			output = run(str(tools / "phase.test"), "-test.run", f"^TestPMSShell$/^{newer}$/^version$",
				"-test.v", "-test.timeout=30s")
			if case not in re.findall(r"^\s*--- PASS: (\S+)", output, re.M):
				raise ValueError(f"missing interpreter rejection check {case}")
			print(f"  EAPI {newer} rejected on Bash {version}")


def stage_command(root, repo, tools):
	# Only the extracted userspace, Gentoo tree and our two static binaries
	# enter the mount namespace. Package state and configuration stay read-only.
	return [
		"bwrap", "--unshare-all", "--die-with-parent", "--new-session", "--clearenv",
		"--setenv", "PATH", "/usr/sbin:/usr/bin:/sbin:/bin", "--setenv", "LC_ALL", "C",
		"--setenv", "HOME", "/tmp", "--ro-bind", str(root), "/", "--tmpfs", "/var/db/repos",
		"--ro-bind", str(repo), "/var/db/repos/gentoo", "--proc", "/proc", "--dev", "/dev",
		"--tmpfs", "/tmp", "--tmpfs", "/run", "--ro-bind", str(tools), "/tmp/tools",
		"--chdir", "/tmp", "--",
	]


def check_system(tools, repo, stage=None):
	command = []
	if stage:
		init, directory = stage
		if init not in ("systemd", "openrc"):
			raise ValueError(f"expected systemd or openrc, got {init}")
		root = Path(directory).resolve(strict=True)
		if root == Path("/") or not (root / "var/db/pkg").is_dir():
			raise ValueError("expected an extracted stage3 with a VDB")
		command = stage_command(root, repo.resolve(strict=True), tools)
		tools = Path("/tmp/tools")

	def run(*args):
		return check_output([*command, *args])

	arise = str(tools / "arise")
	profile = run("readlink", "/etc/portage/make.profile")
	layout = run("bash", "--noprofile", "--norc", "-c",
		'if [[ /bin -ef /usr/bin ]]; then echo merged; else echo split; fi')
	logind = run("bash", "--noprofile", "--norc", "-c",
		'if [[ -x /usr/lib/systemd/systemd-logind ]]; then echo present; else echo absent; fi')
	print(f"{profile} ({layout} /usr, systemd-logind executable {logind})")
	packages = ["sys-apps/portage", "app-shells/bash"]
	if stage:
		packages.append("sys-apps/" + init)
	for package in packages:
		ref = run("portageq", "best_version", "/", package)
		if not ref or run(arise, "installed", "--best", package) != ref:
			raise ValueError(f"installed version mismatch for {package}")
		print(" ", ref)
	for key in ("ARCH", "CHOST"):
		if run("portageq", "envvar", key) != run(arise, "info", "--value", key):
			raise ValueError(f"configuration mismatch for {key}")
	flags = run(arise, "info", "--value", "USE")
	count = compare_flags(run("portageq", "envvar", "USE"), flags)
	print(f"  {count} global USE flags matched Portage")
	vdb = json.loads(run(arise, "--json", "doctor", "vdb"))
	if not vdb["records_read"] or vdb["findings"]:
		raise ValueError("empty or damaged VDB")
	print(f"  {vdb['records_read']} installed records checked")
	check_worker(run, tools, EAPIS)


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--host", action="store_true", help="also compare the current Gentoo host")
	parser.add_argument("--bash", nargs=2, metavar=("EAPI", "BINARY"), action="append", default=[],
		help="test all supported EAPIs on the specified EAPI’s minimum Bash version")
	parser.add_argument("--old-bash", metavar="BINARY", help="check rejection of EAPIs 7–9 on Bash 4.1")
	parser.add_argument("--stage3", nargs=2, metavar=("INIT", "ROOT"), action="append", default=[])
	parser.add_argument("--repo", type=Path, default=Path("/var/db/repos/gentoo"))
	args = parser.parse_args()
	if not (args.host or args.stage3 or args.bash or args.old_bash):
		parser.error("select --host, --bash, --old-bash or --stage3")
	with tempfile.TemporaryDirectory() as directory:
		tools = Path(directory)
		env = dict(os.environ, CGO_ENABLED="0")
		subprocess.run(["go", "test", "-c", "-o", tools / "phase.test", "./internal/phaseproto"],
			cwd=ROOT, env=env, check=True)
		if args.old_bash:
			check_shell(tools, None, args.old_bash)
		for api, binary in args.bash:
			check_shell(tools, api, binary)
		if args.host or args.stage3:
			subprocess.run(["go", "build", "-o", tools / "arise", "./cmd/arise"], cwd=ROOT, env=env, check=True)
		if args.host:
			check_system(tools, args.repo)
		for stage in args.stage3:
			check_system(tools, args.repo, stage)


if __name__ == "__main__":
	try:
		main()
	except (OSError, RuntimeError, ValueError, subprocess.CalledProcessError) as error:
		sys.exit(str(error))
