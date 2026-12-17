"""Generate a candidate comparison snapshot from the two live Go tests."""
from collections import Counter, defaultdict
import csv
from datetime import date
import json
from pathlib import Path
import re
import subprocess

ROOT = Path(__file__).resolve().parents[1]
SNAPSHOT = ROOT / "docs/compatibility/differences.json"
TOOLS = ("arise", "portage", "pkgcore")
EAPIS = ("7", "8", "9")


def group_key(row):
	return (row["kind"], row["expression"], row["example"], *(row[t] for t in TOOLS))


def summarize(rows, kind):
	counts = Counter()
	for row in rows:
		if row["kind"] != kind:
			continue
		count = sum(row["counts"].values())
		counts["distinct"] += count
		for tool in TOOLS[1:]:
			if row[tool] != row["arise"]:
				counts[tool] += count
	return counts


def validate(data):
	seen = set()
	for row in data["rows"]:
		key = group_key(row)
		if row["kind"] not in ("use", "version") or not row["expression"] or key in seen:
			raise ValueError(f"invalid or duplicate comparison {key}")
		seen.add(key)
		if any(type(row[t]) is not bool for t in TOOLS) or len({row[t] for t in TOOLS}) == 1:
			raise ValueError(f"expected a disagreement for {key}")
		if not row["counts"] or any(api not in EAPIS or type(n) is not int or n <= 0 for api, n in row["counts"].items()):
			raise ValueError(f"invalid EAPI counts for {key}")
		if row["status"] != "Open" and not row.get("reason", "").strip():
			raise ValueError(f"reviewed comparison needs a reason for {key}")
	for kind in ("use", "version"):
		counts = summarize(data["rows"], kind)
		expected = data["totals"][kind]
		if counts["distinct"] > expected["checks"] or any(counts[t] != expected[t] for t in TOOLS[1:]):
			raise ValueError(f"incomplete {kind} comparison")


def collect(log, revision, previous):
	# Fail on truncated output or a changed reporting format. Every differing
	# selection must be accounted for once per reference tool.
	report = re.search(r"Portage (\S+) (\d+) selections, (\d+) differences from Arise\s+"
		r"pkgcore (\S+) (\d+) selections, (\d+) differences from Arise", log)
	versions = re.search(r"(\d+) checks, differences from Arise: Portage (\d+), pkgcore (\d+)", log)
	if not report or not versions or report[2] != report[5] or f"Portage {report[1]} pkgcore {report[4]}" not in log:
		raise ValueError("expected complete USE and version comparisons with the same tool versions")
	data = {"schema": 1, "date": date.today().isoformat(), "arise": revision,
		"portage": report[1], "pkgcore": report[4], "totals": {
			"use": {"checks": int(report[2]), "portage": int(report[3]), "pkgcore": int(report[6])},
			"version": dict(zip(("checks", "portage", "pkgcore"), map(int, versions.groups()))),
		}, "rows": []}
	groups = defaultdict(dict)
	for raw in re.findall(r"^\s*witness (.+)$", log, re.M):
		item = json.loads(raw)
		key = ("use", item["required_use"], item["use"], *(item[t] for t in TOOLS))
		if item["eapi"] in groups[key]:
			raise ValueError("duplicate USE witness")
		groups[key][item["eapi"]] = item["selections"]
	for api, atom, cpv, *results in re.findall(
			r"EAPI (\d+) (\S+) (\S+): Arise (True|False), Portage (True|False), pkgcore (True|False)", log):
		key = ("version", atom, cpv, *(v == "True" for v in results))
		if api in groups[key]:
			raise ValueError("duplicate version comparison")
		groups[key][api] = 1
	notes = {group_key(row): row for row in previous}
	for key, counts in sorted(groups.items()):
		row = dict(zip(("kind", "expression", "example", *TOOLS), key))
		row.update(counts=counts, status="Open")
		old = notes.get(key)
		if old and old["counts"].keys() == counts.keys():
			for field in ("status", "reason"):
				if field in old:
					row[field] = old[field]
		data["rows"].append(row)
	validate(data)
	return data


def profile_matrix(out):
	from html import escape

	source = SNAPSHOT.with_name("profile-stacking.json")
	data = json.loads(source.read_text())
	(out / source.name).write_bytes(source.read_bytes())
	rows = []
	checks = differences = 0
	for row in data["rows"]:
		checks += len(row["eapis"])
		if len({row[tool] for tool in TOOLS}) == 1:
			continue
		differences += len(row["eapis"])
		mode, name, *layers = row["args"]
		assignments = "<br>".join(f"<code>{escape(layer)}</code>" for layer in layers)
		answers = "".join(f'<td><code>{escape(row[t])}</code></td>' if row[t] else "<td><em>empty</em></td>" for t in TOOLS)
		apis = escape(", ".join(row["eapis"]))
		rows.append(f'<tr><th scope="row">{escape(name)}<br>EAPI {apis}</th><td>{assignments}</td>{answers}</tr>')
	return f"""
<p>{escape(data['date'])} · Gentooling {escape(data['gentooling'].split('-')[-1])} ·
Portage {escape(data['portage'])} · pkgcore {escape(data['pkgcore'])} ·
<a href="{source.name}" download>Download all profile results (JSON)</a></p>
<details><summary>Show {len(rows)} examples covering {differences} differences in {checks} checks</summary>
<div class="table" tabindex="0" role="region" aria-label="Profile substitutions">
<table><thead><tr><th scope="col">Variable</th><th scope="col">Parent to child</th>
<th scope="col">Arise</th><th scope="col">Portage</th><th scope="col">pkgcore</th></tr></thead>
<tbody>{''.join(rows)}</tbody></table></div></details>"""


def library_rows():
	from html import escape

	results = defaultdict(list)
	with SNAPSHOT.with_name("library-destinations.tsv").open() as stream:
		for row in csv.DictReader(stream, delimiter="\t"):
			values = tuple(row[key] for key in ("PMS", "Portage", "pkgcore"))
			if len(set(values)) > 1:
				results[row["Case"], row["Environment"], values].append(row["EAPI"])
	for (name, inputs, values), apis in results.items():
		tools = " ".join(tool for tool, value in zip(TOOLS, values) if value != values[0])
		anchor = "library-" + escape(name)
		cells = "".join(f'<td class="answer"><span aria-hidden="true">{label}</span>'
			f'<code>{escape(value)}</code></td>' for label, value in zip(("Arise", "Portage", "pkgcore"), values))
		yield f'''<tr id="{anchor}" data-kind="library" data-tools="{tools}" data-apis="{escape(" ".join(apis))}">
<th scope="row"><a href="#{anchor}"><code>{escape(inputs)}</code></a><small>dolib.a under /opt/test</small></th>
<td><a href="https://projects.gentoo.org/pms/9/pms.html#x1-137035x4">{" · ".join(apis)}</a></td>{cells}
<td><a href="#library-destinations">Empty and unset values</a></td></tr>'''


def use_dependency_rows():
	"""Combine only identical outcomes across editions, keeping caller state separate."""
	report = json.loads(SNAPSHOT.with_name("pms-use-dep-results.json").read_text())
	groups = {}
	for case in report["rows"]:
		if case["want"] == case["portage"] == case["pkgcore"]:
			continue
		if case["provider"] != "absent" or case["emerge"] != case["portage"] or case["pmerge"] != case["pkgcore"]:
			raise ValueError("review changed USE dependency observations")
		state = "on" if case["caller"] else "off"
		row = dict(kind="usedep", expression=case["atom"], example=f"Caller x {state}, provider lacks x",
			arise=case["want"], portage=case["portage"], pkgcore=case["pkgcore"], counts={},
			status="Implementation difference", reason="An inactive condition imposes no requirement."
			if case["want"] else "A missing flag has no implicit disabled value.")
		group = groups.setdefault(group_key(row), row)
		group["counts"][case["eapi"]] = 1
	return list(groups.values())


def test_target_rows():
	"""Check both controls before grouping the recursive make differences."""
	report = json.loads(SNAPSHOT.with_name("pms-test-targets.json").read_text())
	expected = {"check": "check", "fallback": "test", "recursive-check": "abort", "recursive-test": "abort"}
	pending = {(api, name) for api in EAPIS for name in expected}
	groups = {}
	for case in report["rows"]:
		api, name = case["eapi"], case["name"]
		if (api, name) not in pending or case["arise"] != expected[name]:
			raise ValueError("unexpected test target case")
		pending.remove((api, name))
		if expected[name] != "abort":
			if any(case[tool] != expected[name] for tool in TOOLS):
				raise ValueError("failed test target control")
			continue
		target = name.removeprefix("recursive-")
		outcome = "test" if target == "check" else "skip"
		if any(case[tool] != outcome for tool in TOOLS[1:]):
			raise ValueError("review changed recursive make results")
		row = dict(kind="target", expression="make " + target, example="Missing " + target + " in a submake",
			arise=False, portage=True, pkgcore=True, counts={}, status="Implementation difference",
			reason="The outer target exists. Its recipe failed.", outcome=outcome)
		groups.setdefault(name, row)["counts"][api] = 1
	if pending:
		raise ValueError("missing test target cases")
	return list(groups.values())


def profile_rows():
	"""Only compare live src_install observations. A saved declaration is a different measurement."""
	from hashlib import sha256

	report = json.loads(SNAPSHOT.with_name("pms-saved-profile-results.json").read_text())
	raw = SNAPSHOT.with_name("pms-saved-profiles.jsonl").read_bytes()
	if sha256(raw).hexdigest() != report["sha256"] or [r["eapi"] for r in report["rows"]] != list(EAPIS):
		raise ValueError("saved profile comparison has incomplete or changed inputs")
	groups = {}
	for case in report["rows"]:
		api = case["eapi"]
		expected = "shell" if api == "9" else "exported"
		if (case["arise"] != expected or case["portage"] != dict(install=expected, saved=False, build_info=False)
				or case["pkgcore"] != dict(install="missing", saved=False)):
			raise ValueError("review changed saved profile results")
		row = dict(kind="profile", expression="USE_EXPAND", example="PROFILE_PROBE in src_install",
			arise=case["arise"], portage=case["portage"]["install"], pkgcore=case["pkgcore"]["install"],
			counts={}, status="Implementation difference", reason="The ordinary profile variable reached all three.")
		groups.setdefault(group_key(row), row)["counts"][api] = 1
	return list(groups.values())


def command_rows():
	"""Group differing exit statuses, retaining matching controls in the download."""
	from hashlib import sha256

	report = json.loads(SNAPSHOT.with_name("pms-command-results.json").read_text())
	raw = SNAPSHOT.with_name("pms-command-status.jsonl").read_bytes()
	cases = list(map(json.loads, raw.splitlines()))
	if sha256(raw).hexdigest() != report["sha256"] or [tc["eapi"] for tc in cases] != list(EAPIS):
		raise ValueError("changed command status fixtures")
	groups = {}
	for case, row in zip(cases, report["rows"], strict=True):
		api = case["eapi"]
		if row["eapi"] != api or row["arise"] != case["want"]:
			raise ValueError("missing or incorrect Arise status trace")
		values = {tool: row[tool].splitlines() for tool in TOOLS}
		for tool, trace in values.items():
			if len(trace) != len(values["arise"]) or any(trace[i] != values["arise"][i] for i in (0, 1, 3)):
				raise ValueError(f"failed {tool} status control")
			if api == "9" and trace[4:] != values["arise"][4:]:
				raise ValueError(f"review changed {tool} pipestatus")
		probes = [(2, "command nonfatal", "Child prints a marker and exits 42", "12.3.1")]
		if api != "9":
			probes.extend([(4, "nonfatal probe_pipe", "assert -n inside the function after false | true", "12.3.6"),
				(5, "nonfatal assert -n", "After false | true", "12.3.6"),
				(6, "nonfatal assert -n", "After true | true", "12.3.6")])
		for i, expr, example, section in probes:
			answers = {tool: values[tool][i] for tool in TOOLS}
			if len(set(answers.values())) > 1:
				item = dict(kind="command", expression=expr, example=example, section=section,
					counts={}, status="Observed result", **answers)
				groups.setdefault(group_key(item), item)["counts"][api] = 1
	return list(groups.values())


def difference_matrix(repo, out):
	from hashlib import sha256
	from html import escape
	from pms import case_references

	data = json.loads(SNAPSHOT.read_text())
	validate(data)
	(out / "differences.json").write_text(json.dumps(data, indent=2) + "\n")
	rows = []
	for row in data["rows"] + use_dependency_rows() + test_target_rows() + profile_rows() + command_rows():
		use = row["kind"] == "use"
		expr, example = row["expression"], row["example"]
		if use:
			op = {"||": "any", "^^": "exactly", "??": "at-most"}[expr.split()[0]]
			pkg, test = "internal/planadapter", "TestPMSUseChoices/{}/" + op
			labels = ("Reject", "Accept")
			detail = "USE = " + (example or "none")
		elif row["kind"] == "command":
			pkg, test = "internal/phaseproto", "TestPMSCommandStatus/{}"
			labels = {"0": "0", "42": "42", "caught": "Caught", "missed": "Missed", "clean": "Success", "rejected": "Failure"}
			detail = example
		elif row["kind"] == "profile":
			pkg, test = "internal/rebuild", "TestPMSSavedProfile/{}/source"
			labels = {"exported": "Exported", "shell": "Shell only", "missing": "Not listed"}
			detail = example
		elif row["kind"] == "target":
			pkg, test = "internal/phaseproto", "TestPMSDefaultTestTarget/{}"
			labels = ("Abort", "Run test" if row["outcome"] == "test" else "Skip")
			detail = example
		elif row["kind"] == "usedep":
			pkg, test = "internal/resolve", "TestPMSUseDependencyCorpus/{}"
			labels = ("Miss", "Match")
			detail = example
		else:
			pkg, test = "internal/resolve", "TestPMSVersionSelection/{}"
			labels = ("Miss", "Match")
			detail = example
		refs = []
		for api in sorted(row["counts"]):
			references = dict(case_references(pkg, test.format(api), api))
			number = "11.1" if row["kind"] == "profile" else row.get("section", next(reversed(references)))
			url = references[number]
			refs.append(f'<a href="{url}" title="PMS {api} §{number}">{api}</a>')
		other = " ".join(t for t in TOOLS[1:] if row[t] != row["arise"])
		anchor = {"target": "target-", "usedep": "usedep-", "profile": "profile-", "command": "command-"}.get(row["kind"], "diff-") + sha256(json.dumps(group_key(row)).encode()).hexdigest()[:12]
		cells = "".join(f'<td class="answer"><span aria-hidden="true">{name}</span>{labels[row[t]]}</td>'
			for t, name in zip(TOOLS, ("Arise", "Portage", "pkgcore")))
		reason = f'<small>{escape(row["reason"])}</small>' if row.get("reason") else ""
		rows.append(f'''<tr id="{anchor}" data-kind="{row['kind']}" data-tools="{other}" data-apis="{' '.join(row['counts'])}">
<th scope="row"><a href="#{anchor}"><code>{escape(expr)}</code></a><small>{escape(detail)}</small></th>
<td><span aria-hidden="true">EAPI </span>{' · '.join(refs)}</td>{cells}<td>{escape(row['status'])}{reason}</td></tr>''')

	rows.extend(library_rows())
	stats = []
	for kind, name in (("use", "USE checks differed"), ("version", "version checks differed")):
		results = summarize(data["rows"], kind)
		stats.append(f'<div><strong>{results["distinct"]:,} of {data["totals"][kind]["checks"]:,}</strong> {name}<small>'
			f'{results["portage"]:,} differ with Portage · {results["pkgcore"]:,} with pkgcore</small></div>')
	rev = data["arise"]
	if not re.fullmatch("[a-f0-9]{40}", rev):
		raise ValueError("expected a full Arise revision")
	return f'''
<p class="diff-meta">{escape(data["date"])} · <a href="{repo}/commit/{rev}">Arise {rev[:7]}</a> ·
Portage {escape(data["portage"])} · pkgcore {escape(data["pkgcore"])} ·
<a download href="differences.json">Download USE and version results (JSON)</a></p>
<div class="diff-stats">{''.join(stats)}</div>
<p>The totals cover USE choices and versions. See the separate
<a href="#use-dependencies">USE dependency results</a>. The <a href="#library-destinations">library checks</a>
use a separate <a download href="library-destinations.tsv">snapshot (TSV)</a>.
Each differing check counts once, even when both tools disagree with Arise.
Rows combine matching examples across EAPIs. Select an expression to link to its row
or an EAPI to read the applicable rule.</p>
<div class="matrix-filter" id="diff-filter" hidden>
<label>Topic<select id="diff-kind"><option value="">All topics</option>
<option value="use">USE choices</option><option value="usedep">USE dependencies</option><option value="version">Version matches</option><option value="command">Command status</option><option value="profile">Profile variables</option><option value="target">Test targets</option><option value="library">Library destinations</option></select></label>
<label>Differs from Arise<select id="diff-tool"><option value="">Either tool</option>
<option value="portage">Portage</option><option value="pkgcore">pkgcore</option>
<option value="portage pkgcore">Both tools</option></select></label>
<label>EAPI<select id="diff-api"><option value="">All</option><option>7</option><option>8</option><option>9</option></select></label>
<label>Search examples<input type="search" id="diff-query" placeholder="Try a? or 1.010"></label>
<output id="diff-count" aria-live="polite"></output>
</div>
<div class="table" id="diff-list" tabindex="0" role="region" aria-label="Package manager disagreements">
<table><thead><tr><th scope="col">Input</th><th scope="col">EAPI</th>
<th scope="col">Arise</th><th scope="col">Portage</th><th scope="col">pkgcore</th>
<th scope="col">Review</th></tr></thead><tbody>{''.join(rows)}</tbody></table></div>'''


if __name__ == "__main__":
	def output(*args):
		return subprocess.check_output(args, cwd=ROOT, text=True)

	if output("git", "status", "--porcelain", "--", "internal", "go.mod", "go.sum", "Makefile"):
		raise SystemExit("Commit changes to the comparison inputs before recording a revision.")
	log = output("make", "compare-use-choices", "compare-version-operators")
	previous = json.loads(SNAPSHOT.read_text())["rows"] if SNAPSHOT.exists() else []
	print(json.dumps(collect(log, output("git", "rev-parse", "HEAD").strip(), previous), indent=2))


def header_matrix(out):
	from html import escape

	source = SNAPSHOT.with_name("eapi-headers.json")
	data = json.loads(source.read_text())
	seen, rows = set(), []
	for row in data["rows"]:
		api, line = row["eapi"], row["source"]
		if api not in ("7", "8", "9") or (api, line) in seen:
			raise ValueError("unexpected or repeated EAPI header")
		seen.add((api, line))
		values = [row[tool] for tool in ("arise", "portage", "pkgcore")]
		if not all(isinstance(value, str) and value for value in values):
			raise ValueError("missing header answer")
		if len(set(values)) == 1:
			continue
		answers = "".join(f"<td><code>{escape(v)}</code></td>" for v in values)
		prefix = escape(json.dumps(line, ensure_ascii=False))
		rows.append(f'<tr><th scope="row"><code>{prefix}</code></th><td>{api}</td>{answers}</tr>')
	if Counter(api for api, _ in seen) != {"7": 24, "8": 24, "9": 24}:
		raise ValueError("incomplete EAPI header comparison")
	(out / source.name).write_text(source.read_text())
	return f"""
<p>Gentooling {escape(data['gentooling'].split('-')[-1])} · Portage {escape(data['portage'])} ·
pkgcore {escape(data['pkgcore'])} · <a href="{source.name}" download>Download all header results (JSON)</a></p>
<details><summary>Show {len(rows)} differing headers from {len(seen)} checks</summary>
<div class="table" tabindex="0" role="region" aria-label="EAPI header results">
<table><thead><tr><th scope="col">Source prefix (JSON)</th><th scope="col">Edition</th>
<th scope="col">Arise</th><th scope="col">Portage</th><th scope="col">pkgcore</th></tr></thead>
<tbody>{''.join(rows)}</tbody></table></div></details>"""
