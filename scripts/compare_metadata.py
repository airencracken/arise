"""Evaluate the trusted chapter 7 fixtures with Portage and pkgcore in disposable trees."""
import grp
import hashlib
import json
import os
from pathlib import Path
import pwd
import subprocess
import tempfile


CORPUS = Path(__file__).resolve().parents[1] / "docs/compatibility/pms-metadata.jsonl"


def prepare(repo, case):
	files = {
		"profiles/repo_name": "probe\n",
		"profiles/categories": "cat\n",
		"metadata/layout.conf": "masters =\ncache-formats = md5-dict\nuse-manifests = false\n",
		"cat/probe/probe-1.ebuild": case["ebuild"],
	}
	for name, body in case["eclasses"].items():
		files[f"eclass/{name}.eclass"] = body
	for name, body in files.items():
		path = repo / name
		path.parent.mkdir(parents=True, exist_ok=True)
		path.write_text(body, encoding="utf-8")


def portage_data(repo):
	cache = repo.parent / "cache"
	cache.mkdir()
	config = f"[DEFAULT]\nmain-repo = probe\n[probe]\nlocation = {repo}\n"
	env = dict(os.environ, PORTAGE_USERNAME=pwd.getpwuid(os.getuid()).pw_name,
		PORTAGE_GRPNAME=grp.getgrgid(os.getgid()).gr_name)
	run = subprocess.run(["egencache", "--config-root", repo.parent, "--repositories-configuration",
		config, "--cache-dir", cache, "--repo=probe", "--update"], env=env, timeout=60,
		stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
	if run.returncode:
		raise RuntimeError(run.stdout)
	entry = repo / "metadata/md5-cache/cat/probe-1"
	data = dict(line.split("=", 1) for line in entry.read_text(encoding="utf-8").splitlines())
	pairs = data["_eclasses_"].split("\t")
	if len(pairs) % 2:
		raise ValueError("truncated Portage eclass metadata")
	data["INHERITED"] = " ".join(pairs[::2])
	return data


def pkgcore_data(repo):
	from pkgcore.ebuild.repository import UnconfiguredTree
	pkg, = UnconfiguredTree(str(repo))
	data = dict(pkg.data)
	data["INHERITED"] = " ".join(data["_eclasses_"])
	return data


def differences(want, data):
	def tokens(key, value):
		fields = value.split()
		return sorted(fields) if key in ("INHERITED", "IUSE", "DEFINED_PHASES") else fields

	return {key: data.get(key, "") for key, value in want.items()
		if tokens(key, value) != tokens(key, data.get(key, ""))}


def main():
	import pkgcore
	import portage
	raw = CORPUS.read_bytes()
	report = dict(portage=portage.VERSION, pkgcore=pkgcore.__version__,
		corpus_sha256=hashlib.sha256(raw).hexdigest(), rows=[])
	failed = False
	for line in raw.splitlines():
		case = json.loads(line)
		row = dict(eapi=case["eapi"], name=case["name"])
		for manager, reader in (("portage", portage_data), ("pkgcore", pkgcore_data)):
			with tempfile.TemporaryDirectory() as directory:
				repo = Path(directory) / "repo"
				prepare(repo, case)
				data = reader(repo)
				row[manager] = {key: data[key] for key in case["want"] if key in data}
				failed |= bool(differences(case["want"], row[manager]))
		report["rows"].append(row)
	print(json.dumps(report, indent=2, sort_keys=True))
	return int(failed)


if __name__ == "__main__":
	raise SystemExit(main())
