"""Replay the pinned Gentooling profile corpus in disposable roots."""
import json
from pathlib import Path
import re
import subprocess
import tempfile

import pkgcore
import portage
from pkgcore.config import load_config
from pkgcore.ebuild.eapi import get_eapi
from pkgcore.ebuild.ebuild_src import package
from portage._sets.profiles import PackagesSystemSet
from portage.versions import _pkg_str

MODULE = "github.com/airencracken/gentooling"


def prepare(root, case):
	name, keywords, flags, *files = case["args"]
	for item in files:
		kind, rel, data = item.split(":", 2)
		path = root / rel
		if not path.resolve().is_relative_to(root):
			raise ValueError(rel)
		path.parent.mkdir(exist_ok=True, parents=True)
		if kind == "file":
			path.write_text(data)
		elif kind == "link" and (path.parent / data).resolve().is_relative_to(root):
			path.symlink_to(data)
		else:
			raise ValueError(item)
	conf = root / "etc/portage"
	(conf / "repos.conf").write_text(
		f"[DEFAULT]\nmain-repo = gentoo\n[gentoo]\nlocation = {root}/gentoo\n[base]\nlocation = {root}/base\n")
	for repo in ("base", "gentoo"):
		(root / repo / "metadata").mkdir()
		(root / repo / "metadata/layout.conf").write_text(
			"masters =\nuse-manifests = false\nprofile-formats = portage-2 profile-set profile-repo-deps\n")
		(root / repo / "profiles/arch.list").write_text("amd64\narm64\n")
		(root / repo / "profiles/categories").write_text("cat\n")
	(conf / "make.conf").write_text('ACCEPT_LICENSE="*"\nCHOST="x86_64-pc-linux-gnu"\nACCEPT_KEYWORDS="amd64"\n')
	(root / "gentoo/licenses").mkdir()
	(root / "gentoo/licenses/MIT").write_text("fixture")
	(root / "gentoo/cat/pkg").mkdir(parents=True)
	(root / "gentoo/cat/pkg/pkg-1.ebuild").write_text(
		f'EAPI={case["eapi"]}\nDESCRIPTION=fixture\nIUSE="{flags}"\nKEYWORDS="{keywords}"\nSLOT=0\nLICENSE=MIT\n')
	return conf, dict(EAPI=case["eapi"], KEYWORDS=keywords, IUSE=flags, SLOT="0", repository="gentoo", LICENSE="MIT")


def compare(root, case, got):
	conf, data = prepare(root, case)
	flags = set(data["IUSE"].split())
	cpv = "cat/pkg-1"
	base = portage.config(config_root=str(root), target_root=str(root), env={})
	system = sorted(map(str, PackagesSystemSet(base._locations_manager.profiles_complex).getAtoms()))
	stable = base._isStable(_pkg_str(cpv, metadata=data, settings=base))
	if base._getMissingKeywords(cpv, data):
		raise ValueError(f"Portage masked {case['id']}")
	base.setcpv(cpv, mydb=data)
	p = dict(system=system, stable=stable, use=sorted(set(base["PORTAGE_USE"].split()) & flags))
	domain = load_config(location=str(conf), user_conf_file=None, system_conf_file=None).get_default("domain")
	pkg = package(None, domain.source_repos_raw["gentoo"], "cat", "pkg", "1")
	object.__setattr__(pkg, "data", data.copy())
	object.__setattr__(pkg, "eapi", get_eapi(data["EAPI"]))
	if not domain._pkg_filters()[0].match(pkg):
		raise ValueError(f"pkgcore masked {case['id']}")
	_, use, _ = domain.get_package_domain(pkg).get_package_use_unconfigured(pkg)
	k = dict(system=sorted(map(str, domain.profile.system)), use=sorted(set(use) & flags))

	# Require both command front ends to reproduce the library answers.
	env = dict(PATH="/usr/bin:/bin", PORTAGE_CONFIGROOT=str(root), ROOT=str(root),
		PORTAGE_TMPDIR=str(root), HOME=str(root), LANG="C", PYTHONDONTWRITEBYTECODE="1")
	for cmd, result in ((["emerge", "--color=n", "--autounmask=n"], p),
			(["pmerge", "--config", str(conf), "--color=false"], k)):
		run = subprocess.run(cmd + ["--pretend", "--nodeps", "--verbose", "cat/pkg"],
			env=env, cwd=root, text=True, capture_output=True, timeout=30)
		match = re.search('USE="([^"]*)"', run.stdout)
		if run.returncode or not match:
			raise ValueError(f"{cmd[0]} case {case['id']}: {run.stdout} {run.stderr}")
		enabled = sorted(flags & {token.strip("()") for token in match[1].split()})
		if enabled != result["use"]:
			raise ValueError(f"{cmd[0]} case {case['id']}: {enabled} vs {result['use']}")
	answer = dict(field.split("=") for field in got.split())
	arise = dict(system=sorted(answer["system"].split(",")), stable=answer["stable"] == "true", use=answer["use"].split(","))
	accept = conf / "package.accept_keywords"
	return dict(eapi=case["eapi"], name=case["args"][0], keywords=data["KEYWORDS"],
		extra=accept.read_text().split()[1:] if accept.exists() else [], arise=arise, portage=p, pkgcore=k)


def main():
	version = subprocess.check_output(["go", "list", "-m", "-f", "{{.Version}}", MODULE], text=True).strip()
	corpus = subprocess.check_output(["go", "run", MODULE + "/cmd/pmscheck", "-op", "profile-policy", "-export"], text=True)
	cases = list(map(json.loads, corpus.splitlines()))
	requests = "".join(json.dumps({k: c[k] for k in ("id", "op", "args", "eapi")}) + "\n" for c in cases)
	answers = subprocess.check_output(["go", "run", "./cmd/arise-pms-adapter"], input=requests, text=True)
	rows = []
	for case, answer in zip(cases, map(json.loads, answers.splitlines()), strict=True):
		if case["op"] != "profile-policy" or answer != dict(id=case["id"], got=case["want"]):
			raise ValueError(f"unexpected Arise result {answer}")
		if answer["got"] != "reject":
			with tempfile.TemporaryDirectory() as path:
				rows.append(compare(Path(path).resolve(), case, answer["got"]))
	if not rows:
		raise ValueError("empty profile corpus")
	print(json.dumps(dict(gentooling=version, portage=portage.VERSION, pkgcore=pkgcore.__version__, rows=rows), indent=2))


if __name__ == "__main__":
	main()
