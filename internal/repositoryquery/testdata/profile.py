"""Compare cached versions without sourcing ebuilds or writing metadata."""
from collections import Counter, defaultdict
import json
from pathlib import Path
import sys
import tempfile

import portage
from portage.versions import _pkg_str


def portage_result(base, cpv, data):
	accepted = not base._getMissingKeywords(cpv, data)
	stable = accepted and base._isStable(_pkg_str(cpv, metadata=data, settings=base))
	if not data.get("REQUIRED_USE"):
		return accepted, stable, None, None
	settings = portage.config(clone=base)
	settings.setcpv(cpv, mydb=data)
	flags = {x.lstrip("+-") for x in data["IUSE"].split()} | set(settings._iuse_effective)
	use = frozenset(settings.get("PORTAGE_USE", "").split())
	try:
		ok = portage.dep.check_required_use(data["REQUIRED_USE"], use, flags.__contains__, eapi=data["EAPI"])
	except portage.exception.InvalidDependString:
		ok = False
	return accepted, stable, bool(ok), use


def pkgcore_reader(config, arch):
	import pkgcore
	from pkgcore.config import load_config
	from pkgcore.ebuild.cpv import CPV
	from pkgcore.ebuild.eapi import get_eapi
	from pkgcore.ebuild.ebuild_src import package

	domain = load_config(location=str(config), user_conf_file=None, system_conf_file=None).get_default("domain")
	if domain.arch != arch:
		sys.exit(f"pkgcore ARCH {domain.arch} differs from {arch}")
	print("pkgcore", pkgcore.__version__, "package.accept_keywords rules", len(domain.pkg_accept_keywords))
	keywords = domain._pkg_filters()[0]
	repos = domain.source_repos_raw

	def evaluate(cpv, data, shared_use):
		ver = CPV(cpv, versioned=True)
		pkg = package(None, repos[data["repository"]], ver.category, ver.package, ver.fullver)
		# Supply the same md5-cache fields to the native package accessors.
		object.__setattr__(pkg, "data", data.copy())
		object.__setattr__(pkg, "eapi", get_eapi(data["EAPI"]))
		accepted = keywords.match(pkg)
		if shared_use is None:
			return accepted, None, None, None
		_, use, _ = domain.get_package_domain(pkg).get_package_use_unconfigured(pkg)

		def satisfied(flags):
			return all(rule.match(flags) for rule in pkg.required_use.evaluate_depset(flags))

		return accepted, satisfied(use), satisfied(shared_use), use
	return evaluate


def compare(root, arch, config, include_pkgcore):
	base = portage.settings
	if Path(base["PORTAGE_CONFIGROOT"]).resolve() != root.resolve() or not arch or base["ARCH"] != arch:
		sys.exit("Portage root or architecture differs from Arise")
	print("Portage", portage.VERSION, arch, base.profile_path)
	reader = pkgcore_reader(config, arch) if include_pkgcore else None
	counts = defaultdict(Counter)
	examples = Counter()
	for line in sys.stdin:
		path, repo, cpv, api, accepted, stable, required = json.loads(line)
		data = dict(s.split("=", 1) for s in Path(path).read_text().splitlines() if "=" in s)
		if api != data.get("EAPI") or (required is not None) != bool(data.get("REQUIRED_USE")):
			sys.exit(f"inconsistent metadata at {path}")
		data["repository"] = repo
		for key in ("PROPERTIES", "RESTRICT", "SLOT", "IUSE", "KEYWORDS", "LICENSE"):
			data.setdefault(key, "")
		stats = counts[api]
		stats["versions"] += 1
		stats["required"] += required is not None
		pkw, ps, pr, flags = portage_result(base, cpv, data)
		if (accepted, stable, required) != (pkw, ps, pr):
			stats["portage"] += 1
			if examples["portage"] < 5:
				print(f"{cpv}::{repo} keywords/stable/required Arise {(accepted, stable, required)} Portage {(pkw, ps, pr)}")
			examples["portage"] += 1
		if reader:
			kw, own, shared, use = reader(cpv, data, flags)
			stats["pkgcore_keywords"] += kw != accepted
			stats["pkgcore_required"] += own != required
			stats["shared_use"] += shared != pr
			if kw != accepted and examples["keywords"] < 5:
				print(f"{cpv}::{repo} KEYWORDS Arise {accepted} Portage {pkw} pkgcore {kw}")
				examples["keywords"] += 1
			if own != required and examples["pkgcore"] < 5:
				diff = sorted((flags ^ use) & {f.strip("!?") for f in data["REQUIRED_USE"].split()})
				print(f"{cpv}::{repo} REQUIRED_USE Arise {required} Portage {pr} pkgcore {own} pkgcore with Portage USE {shared} differing flags {diff}")
				examples["pkgcore"] += 1
	print("EAPI versions required | differences from Arise: Portage", "pkgcore-keywords pkgcore-required | pkgcore vs Portage with identical USE" if reader else "")
	for api, c in sorted(counts.items()):
		print(api, c["versions"], c["required"], "|", c["portage"], *([c["pkgcore_keywords"], c["pkgcore_required"], "|", c["shared_use"]] if reader else []))
	if set(counts) != {"7", "8", "9"} or any(not c["required"] for c in counts.values()):
		sys.exit("need cached REQUIRED_USE records for all supported EAPIs")
	if examples["portage"]:
		sys.exit("Portage results differ")


if __name__ == "__main__":
	root = Path(sys.argv[1])
	# pkgcore ignores fragments below a hidden directory, even above etc.
	with tempfile.TemporaryDirectory() as tmp:
		config = Path(tmp) / "portage"
		config.symlink_to(root / "etc/portage")
		compare(root, sys.argv[2], config, "--pkgcore" in sys.argv)
