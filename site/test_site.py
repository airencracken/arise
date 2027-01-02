"""Contract checks for the generated project site, run after build.py."""
import hashlib
import json
import unittest
from html.parser import HTMLParser
from urllib.parse import urlsplit

from build import OUT, REPO, ROOT, VERSION, benchmark_values, render


class Page(HTMLParser):
	def __init__(self, path):
		super().__init__()
		self.ids = []
		self.links = []
		self.headings = 0
		self.videos = []
		self.html = path.read_text()
		self.feed(self.html)
		self.close()

	def handle_starttag(self, tag, attrs):
		if tag == "video":
			self.videos.append(dict(attrs))
		if tag == "h1":
			self.headings += 1
		for key, value in attrs:
			if key == "id":
				self.ids.append(value)
			if key in ("href", "src", "poster"):
				self.links.append(value)


class SiteTests(unittest.TestCase):
	@classmethod
	def setUpClass(cls):
		cls.pages = {p.name: Page(p) for p in OUT.glob("*.html")}

	def test_related_tools(self):
		for name in ("awaken", "maize", "gentooling"):
			self.assertIn("https://airencracken.github.io/" + name + "/", self.pages["index.html"].links)

	def test_dashboard_review(self):
		home = self.pages["index.html"]
		self.assertIn("dashboard.html#review-pending-changes", home.links)
		self.assertIn("./arise-tui --pretend tui", home.html)
		guide = self.pages["dashboard.html"]
		self.assertIn("what-gets-applied", guide.ids)
		self.assertIn("dashboard.html#save-a-draft-and-compare-costs", home.links)
		self.assertIn("draft preview desktop --without www-client/firefox", guide.html)
		self.assertIn("dashboard.html#choose-a-version", home.links)
		self.assertIn("find-and-revise-a-request", guide.ids)
		for phrase in ("one request", "single installed version", "longest estimates", "world entries", "current news"):
			self.assertIn(phrase, guide.html)

	def test_links_and_fragments_under_project_prefix(self):
		self.assertIn("index.html", self.pages)
		for name, page in self.pages.items():
			with self.subTest(page=name):
				self.assertEqual(page.headings, 1)
				self.assertEqual(len(set(page.ids)), len(page.ids))
				for href in page.links:
					url = urlsplit(href)
					if url.scheme:
						self.assertIn(url.scheme, ("https", "http", "mailto"))
						continue
					self.assertFalse(href.startswith(("/", "..")), href)
					target = "index.html" if url.path == "./" else url.path or name
					self.assertTrue((OUT / target).is_file(), href)
					if url.fragment:
						self.assertIn(url.fragment, self.pages[target].ids, href)

	def test_task_guides_and_examples(self):
		self.assertIn("docs.html", self.pages["index.html"].links)
		self.assertIn("json.html", self.pages["docs.html"].links)
		self.assertIn("history.html", self.pages["docs.html"].links)
		self.assertIn("arise --pretend install app-editors/vim", self.pages["commands.html"].html)
		self.assertIn("--compiler-jobs=8", self.pages["history.html"].html)
		self.assertIn("Share compiler jobs", self.pages["history.html"].html)
		self.assertIn("docs/performance-results.md", self.pages["benchmarks.html"].html)
		self.assertNotIn("make static", self.pages["install.html"].html)

	def test_recovery_navigation(self):
		self.assertIn("rescue.html#resolve-an-interrupted-package", self.pages["index.html"].links)
		docs = self.pages["docs.html"]
		self.assertIn("rescue-lab.html#resume-a-workstation-upgrade-after-reboot", self.pages["index.html"].links)
		self.assertIn("rescue-lab.html", docs.links)
		self.assertIn("test-lanes.html#small-server-world-update", docs.links)
		self.assertIn("rescue-lab.html#check-the-package-checkpoint", self.pages["benchmarks.html"].links)
		self.assertIn('<details class="guides" open>', self.pages["rescue.html"].html)

	def test_workstation_medians(self):
		import csv
		from statistics import median
		page = self.pages["benchmarks.html"]
		self.assertIn("workstation-previews.csv", page.links)
		with (OUT / "workstation-previews.csv").open() as sample:
			groups = {}
			for row in csv.DictReader(sample):
				groups.setdefault((row["task"], row["index"]), []).append(row)
		self.assertEqual(len(groups), 6)
		section = page.html.split('id="checking-a-damaged-workstation">', 1)[1].split("<h2", 1)[0]
		for group in groups.values():
			self.assertEqual([int(row["pair"]) for row in group], list(range(1, 6)))
			for key in ("before_ms", "after_ms"):
				value = median(int(row[key]) for row in group)
				self.assertIn(f">{value:,} ms</td>", section)

	def test_locked_check_medians(self):
		import csv
		import re
		from statistics import median
		page = self.pages["benchmarks.html"]
		self.assertIn("locked-checks.csv", page.links)
		with (OUT / "locked-checks.csv").open() as sample:
			rows = list(csv.DictReader(sample))
		self.assertEqual([int(r["pair"]) for r in rows], list(range(1, 7)))
		self.assertEqual([r["first"] for r in rows], ["before", "after"] * 3)
		section = page.html.split('id="checking-installed-state-during-an-update">', 1)[1].split("<h2", 1)[0]
		for key, scale, unit in (("ns", 1_000_000, "ms"), ("bytes", 1 << 20, "MiB")):
			values = []
			for build in ("before", "after"):
				value = median(int(r[f"{build}_{key}"]) for r in rows) / scale
				values.append(f"{value:,.0f} {unit}")
			self.assertIn(values, [re.findall(r"<td[^>]*>([^<]*)</td>", row)[1:] for row in section.split("</tr>")])

	def test_compatibility_tracks(self):
		self.assertIn("evidence.html", self.pages["docs.html"].links)
		matrix = self.pages["evidence.html"]
		for track in ("pms", "interop", "recovery"):
			self.assertIn("make test-" + track, matrix.html)
		for page in ("pms.html", "compatibility.html", "rescue.html"):
			self.assertIn(page, matrix.links)
		self.assertIn("Complete requirements audit", self.pages["pms.html"].html)
		self.assertIn("pms.html#compare-profile-decisions", matrix.links)
		self.assertIn("pms.html#compare-use-constraints", matrix.links)
		for text in ("make compare-required-use", "make compare-pipestatus", "make test-live-profile", "make compare-profiles", "pkgcore", "identical USE"):
			self.assertIn(text, self.pages["pms.html"].html)

	def test_snapshot_comparison_links_to_rehearsal(self):
		page = self.pages["differences.html"]
		self.assertIn("rescue-lab.html#upgrading-across-gentoo-snapshots", page.links)
		for name in ("app-eselect/eselect-pinentry", "acct-group/root", "sys-apps/shadow",
					 "@changed-deps", "sys-auth/pambase"):
			self.assertIn(name, page.html)

	def test_disagreement_matrix(self):
		from differences import SNAPSHOT, validate
		page = self.pages["differences.html"]
		for origin in ("pms.html", "evidence.html"):
			self.assertIn("differences.html", self.pages[origin].links)
		self.assertIn("differences.json", page.links)
		self.assertIn("library-destinations.tsv", page.links)
		self.assertIn("interactive-plans.tsv", page.links)
		self.assertIn("#library-empty-abi", page.links)
		self.assertIn("#library-empty-map", page.links)
		self.assertIn('value="library"', page.html)
		self.assertEqual(page.html.count('data-kind="library" data-tools="portage pkgcore" data-apis="7 8 9"'), 2)
		data = json.loads((OUT / "differences.json").read_text())
		self.assertEqual(data, json.loads(SNAPSHOT.read_text()))
		validate(data)
		anchors = [i for i in page.ids if i.startswith("diff-") and len(i) == 17]
		self.assertEqual(len(anchors), len(data["rows"]))
		for anchor in anchors:
			self.assertIn("#" + anchor, page.links)
		self.assertIn(REPO + "/commit/" + data["arise"], page.links)
		for tool in ("portage", "pkgcore"):
			self.assertIn(data[tool], page.html)
		for row in data["rows"]:
			for api in row["counts"]:
				self.assertIn(f'title="PMS {api} §', page.html)

	def test_command_status(self):
		page = self.pages["differences.html"]
		self.assertIn('value="command"', page.html)
		self.assertIn("command-exit-status", page.ids)
		for tool, apis, count in (("portage", "7 8", 2), ("pkgcore", "7 8 9", 1)):
			self.assertEqual(page.html.count(f'data-kind="command" data-tools="{tool}" data-apis="{apis}"'), count)
		for file in ("pms-command-status.jsonl", "pms-command-results.json"):
			self.assertIn(file, page.links)

	def test_saved_profiles(self):
		page = self.pages["differences.html"]
		self.assertIn('value="profile"', page.html)
		self.assertIn("saved-profile-variables", page.ids)
		for apis in ("7 8", "9"):
			self.assertEqual(page.html.count(f'data-kind="profile" data-tools="pkgcore" data-apis="{apis}"'), 1)
		for file in ("pms-saved-profiles.jsonl", "pms-saved-profile-results.json"):
			self.assertIn(file, page.links)
		cases = [json.loads(line) for line in (OUT / "pms-saved-profiles.jsonl").read_text().splitlines()]
		self.assertEqual([tc["eapi"] for tc in cases], list("789"))
		for tc in cases:
			self.assertEqual(tc["trace"].count("build shell" if tc["eapi"] == "9" else "build exported"), 4)

	def test_source_phases(self):
		page = self.pages["differences.html"]
		self.assertIn('value="target"', page.html)
		self.assertIn("recursive-make", page.ids)
		self.assertIn("pms-test-targets.json", page.links)
		self.assertEqual(page.html.count('data-kind="target" data-tools="portage pkgcore" data-apis="7 8 9"'), 2)
		cases = [json.loads(line) for line in (OUT / "pms-phase-order.jsonl").read_text().splitlines()]
		self.assertEqual(len(cases), 9)
		self.assertEqual({(case["eapi"], case["name"]) for case in cases},
			{(api, mode) for api in "789" for mode in ("enabled", "disabled", "restricted")})
		for case in cases:
			self.assertEqual(sum(item.endswith(" src_test") for item in case["trace"]), 4 if case["name"] == "enabled" else 0)

	def test_use_dependency_examples(self):
		page = self.pages["differences.html"]
		self.assertIn('value="usedep"', page.html)
		self.assertIn("use-dependencies", page.ids)
		for tool, count in (("portage", 2), ("pkgcore", 6)):
			self.assertEqual(page.html.count(f'data-kind="usedep" data-tools="{tool}" data-apis="7 8 9"'), count)
		for name in ("pms-use-deps.jsonl", "pms-use-dep-results.json"):
			self.assertIn(name, page.links)
		anchors = [i for i in page.ids if i.startswith("usedep-")]
		self.assertEqual(len(anchors), 8)
		for anchor in anchors:
			self.assertIn("#" + anchor, page.links)

	def test_use_differences(self):
		from differences import summarize
		data = json.loads((OUT / "differences.json").read_text())
		self.assertEqual(data["totals"]["use"], {"checks": 2376, "portage": 96, "pkgcore": 300})
		self.assertEqual(summarize(data["rows"], "use")["distinct"], 300)
		examples = [r for r in data["rows"] if r["kind"] == "use"]
		self.assertEqual(len(examples), 15)
		for row in examples:
			self.assertEqual(set(row["counts"]), set("789"))
			self.assertEqual(row["status"], "Implementation difference")
			self.assertIn(row["reason"], self.pages["differences.html"].html)
		self.assertIn("use-audit.html", self.pages["differences.html"].links)
		self.assertIn("use-audit.html", self.pages["pms.html"].links)
		self.assertIn("differences.html#use-choices", self.pages["use-audit.html"].links)

	def test_header_differences(self):
		from differences import SNAPSHOT
		page = self.pages["differences.html"]
		self.assertIn("eapi-audit.html", page.links)
		self.assertIn("eapi-headers.json", page.links)
		self.assertIn("eapi-audit.html", self.pages["pms.html"].links)
		self.assertIn("differences.html#eapi-headers", self.pages["eapi-audit.html"].links)
		data = json.loads((OUT / "eapi-headers.json").read_text())
		self.assertEqual(data, json.loads(SNAPSHOT.with_name("eapi-headers.json").read_text()))
		self.assertEqual(len(data["rows"]), 72)
		for manager, count in (("portage", 6), ("pkgcore", 30)):
			self.assertEqual(sum(r[manager] != r["arise"] for r in data["rows"]), count)
		self.assertIn("Show 30 differing headers from 72 checks", page.html)
		self.assertIn(r"EAPI=9\r\n", page.html)
		self.assertIn(r"\u000b\nEAPI=7", page.html)

	def test_tree_differences(self):
		page = self.pages["differences.html"]
		self.assertIn("tree-audit.html", page.links)
		self.assertIn("make compare-tree", page.html)
		self.assertIn("pkg-2.ebuild", page.html)
		self.assertIn("tree-audit.html", self.pages["pms.html"].links)
		self.assertIn("differences.html#repository-versions", self.pages["tree-audit.html"].links)

	def test_manager_handoff(self):
		for page in ("differences.html", "installed-state.html"):
			self.assertIn("manager-handoff.json", self.pages[page].links)
		data = (OUT / "manager-handoff.json").read_bytes()
		self.assertEqual(data, (ROOT / "docs/compatibility/manager-handoff.json").read_bytes())
		rows = json.loads(data)
		self.assertEqual(len(rows), 6)
		for row in rows:
			arise = row["second"] == "arise"
			self.assertEqual(row["replaced_by_version"], "[]" if arise else "[unset]")
			self.assertEqual(row["world_after_unmerge"], ["app-test/moved-handoff"] if arise else [])

	def test_pkgcore_transactions(self):
		for page in ("differences.html", "installed-state.html"):
			self.assertIn("pkgcore-handoff.json", self.pages[page].links)
		path = OUT / "pkgcore-handoff.json"
		self.assertEqual(path.read_bytes(), (ROOT / "docs/compatibility" / path.name).read_bytes())
		rows = json.loads(path.read_bytes())
		self.assertEqual(len(rows), 6)
		for row in rows:
			self.assertEqual(row["pkgcore"], "pkgcore 0.12.51")
			self.assertEqual(row["mover"], "arise")
			first = row["first"] == "pmerge"
			self.assertEqual(row["first_replacing_versions"], "[unset]" if first else "[]")
			self.assertEqual(row["pconfig_status"], [1, 1] if first else [1, 1, 1])

	def test_working_directories(self):
		from differences import SNAPSHOT
		page = self.pages["differences.html"]
		self.assertIn("working-directories.json", page.links)
		self.assertIn("block-operators.html", self.pages["pms.html"].links)
		self.assertIn("differences.html#runtime-blockers", self.pages["block-operators.html"].links)
		self.assertIn("differences.html#source-phase-directories", self.pages["pms.html"].links)
		data = json.loads((OUT / "working-directories.json").read_text())
		self.assertEqual(data, json.loads(SNAPSHOT.with_name("working-directories.json").read_text()))
		self.assertEqual(len(data["rows"]), 39)
		for api in "789":
			rows = [r for r in data["rows"] if r["eapi"] == api]
			self.assertEqual(len({r["name"] for r in rows}), 13)
			self.assertTrue(all(r["ebuild"]["result"] == r["arise"] for r in rows))
			self.assertEqual({r["name"] for r in rows if r["pebuild"]["result"] != r["arise"]}, {"custom", "inherited"})
			self.assertEqual(sum(r["pebuild"] == {"result": "reject", "exit": 0} for r in rows), 6)
			for row in rows:
				if row["name"] in ("custom", "inherited"):
					self.assertEqual(row["arise"], "reject")
					self.assertEqual(row["pebuild"]["result"], "WORKDIR")

	def test_phase_variable_results(self):
		from differences import SNAPSHOT
		self.assertIn("phase-variables.json", self.pages["differences.html"].links)
		self.assertIn("pms-variables.jsonl", self.pages["phase-environment.html"].links)
		data = json.loads((OUT / "phase-variables.json").read_text())
		self.assertEqual(data, json.loads(SNAPSHOT.with_name("phase-variables.json").read_text()))
		self.assertEqual([r["eapi"] for r in data["rows"]], list("789"))
		self.assertEqual([r["checks"] for r in data["rows"]], [141, 144, 152])
		for row, counts in zip(data["rows"], [(0, 12), (0, 12), (7, 38)]):
			self.assertEqual(row["arise"], "pass")
			for tool, count in zip(("ebuild", "pebuild"), counts):
				self.assertEqual(len(row[tool]), count)
				self.assertEqual(len({(d["phase"], d["name"]) for d in row[tool]}), count)
				for d in row[tool]:
					self.assertIn(d["phase"], data["phases"])
					self.assertNotEqual(d["observed"], d["expected"])

	def test_phase_environments(self):
		from differences import SNAPSHOT
		page = self.pages["differences.html"]
		self.assertIn("phase-environment.json", page.links)
		self.assertIn("phase-environment.html", page.links)
		data = json.loads((OUT / "phase-environment.json").read_text())
		self.assertEqual(data, json.loads(SNAPSHOT.with_name("phase-environment.json").read_text()))
		self.assertTrue(data["local_group"])
		self.assertEqual(len(data["rows"]), 24)
		for api in "789":
			rows = [r for r in data["rows"] if r["eapi"] == api]
			self.assertEqual(len({r["name"] for r in rows}), 8)
			self.assertTrue(all(r["profile"] != api and r["arise"] == "pass" for r in rows))
			for tool, expected in (("ebuild", {"profile"}), ("pebuild", {"profile", "forbidden", "identity"})):
				if api == "9":
					expected.add("eclasses" if tool == "ebuild" else "external")
				self.assertEqual({r["name"] for r in rows if r[tool]["result"] != "pass"}, expected)
			self.assertTrue(all(r["pebuild"]["exit"] == 0 for r in rows))

	def test_profile_policy(self):
		from differences import SNAPSHOT
		page = self.pages["differences.html"]
		self.assertIn("profile-policy.json", page.links)
		self.assertIn("profile-policy.html", page.links)
		data = json.loads((OUT / "profile-policy.json").read_text())
		self.assertEqual(data, json.loads(SNAPSHOT.with_name("profile-policy.json").read_text()))
		self.assertEqual(len(data["rows"]), 67)
		corpus = "pms-profile-inputs.jsonl"
		for name in ("profile-policy", "differences"):
			self.assertIn(corpus, self.pages[name + ".html"].links)
		cases = [json.loads(line) for line in (OUT / corpus).read_text().splitlines()]
		self.assertEqual([c["id"] for c in cases], list(range(17012, 17088)))
		self.assertEqual(sum(c["want"] == "reject" for c in cases), 9)
		expected = {(c["eapi"], c["args"][0]): c["want"] for c in cases if c["want"] != "reject"}
		self.assertEqual(len(expected), 67)
		for api in "789":
			rows = [r for r in data["rows"] if r["eapi"] == api]
			self.assertEqual(len({r["name"] for r in rows}), 23 if api == "9" else 22)
			removals = {"remove-line", "remove-distinct", "remove-mask", "remove-force",
				"remove-stable-mask", "remove-stable-force"}
			if api == "9":
				removals.add("remove-stable")
			for r in rows:
				got = r["arise"]
				self.assertEqual(got["system"], r["portage"]["system"])
				self.assertEqual(got["stable"], r["portage"]["stable"])
				self.assertEqual(got["system"], r["pkgcore"]["system"])
				want = dict(pair.split("=") for pair in expected.pop((api, r["name"])).split())
				self.assertEqual(sorted(want["system"].split(",")), got["system"])
				self.assertEqual(want["stable"], str(got["stable"]).lower())
				self.assertEqual(want["use"].split(","), got["use"])
				if r["name"].startswith("remove-"):
					self.assertEqual(r["portage"]["use"], r["pkgcore"]["use"])
			self.assertEqual({r["name"] for r in rows if r["arise"]["use"] != r["portage"]["use"]}, removals)
			self.assertEqual({r["name"] for r in rows if r["arise"]["use"] != r["pkgcore"]["use"]},
				removals | {"also-testing", "foreign-testing", "foreign-stable", "all-testing", "unrestricted"})
		self.assertEqual(expected, {})

	def test_profile_differences(self):
		from differences import SNAPSHOT
		page = self.pages["differences.html"]
		self.assertIn("profile-stacking.json", page.links)
		data = json.loads((OUT / "profile-stacking.json").read_text())
		self.assertEqual(data, json.loads(SNAPSHOT.with_name("profile-stacking.json").read_text()))
		from runpy import run_path
		from build import ROOT
		profile_cases = run_path(str(ROOT / "scripts/check_compatibility.py"))["profile_cases"]
		for api in ("7", "8", "9"):
			cases = [tuple(r["args"]) for r in data["rows"] if api in r["eapis"]]
			self.assertEqual(len(cases), len(profile_cases(api)))
			self.assertEqual(len(cases), len(set(cases)))
		different = [r for r in data["rows"] if len({r["arise"], r["portage"], r["pkgcore"]}) > 1]
		self.assertIn(f"Show {len(different)} examples covering {sum(len(r['eapis']) for r in different)} differences", page.html)

	def test_difference_refresh(self):
		from differences import collect, summarize, validate
		log = """Portage 1 64 selections, 2 differences from Arise
pkgcore 2 64 selections, 2 differences from Arise
witness {"eapi":"7","required_use":"^^ ( a b )","use":"","arise":true,"portage":false,"pkgcore":false,"selections":1}
witness {"eapi":"8","required_use":"^^ ( a b )","use":"","arise":true,"portage":false,"pkgcore":false,"selections":1}
Portage 1 pkgcore 2
EAPI 9 ~cat/lib-1 cat/lib-1-r1: Arise True, Portage False, pkgcore True
54 checks, differences from Arise: Portage 1, pkgcore 0"""
		data = collect(log, "a" * 40, [])
		rows = data["rows"]
		self.assertEqual(len(rows), 2)
		self.assertEqual(rows[0]["counts"], {"7": 1, "8": 1})
		self.assertEqual(summarize(rows, "use")["distinct"], 2)
		self.assertEqual(summarize(rows, "version")["pkgcore"], 0)
		rows[0]["status"] = "Reviewed"
		with self.assertRaises(ValueError):
			validate(data)
		rows[0]["reason"] = "Reviewed against the expression fixture"
		self.assertEqual(collect(log, "b" * 40, rows)["rows"], rows)
		changed = collect(log.replace("^^", "||"), "b" * 40, rows)
		self.assertEqual(changed["rows"][0]["status"], "Open")
		for invalid in (log.split("54 checks")[0], log.replace("EAPI 9", "missing"),
				log.replace('"8"', '"7"'), log.replace("Portage 1 pkgcore", "Portage 3 pkgcore")):
			with self.assertRaises(ValueError):
				collect(invalid, "a" * 40, [])

	def test_required_case_index(self):
		from runpy import run_path
		from build import ROOT

		page = self.pages["evidence.html"]
		checks = run_path(str(ROOT / "scripts/check_compatibility.py"))["CHECKS"]
		for track, packages in checks.items():
			names = [name for cases in packages.values() for name in cases]
			self.assertEqual(page.html.count(f'data-track="{track}"'), len(names))
			for name in names:
				self.assertIn(f">{name}</a>", page.html, name)
		for label in ("7", "8", "9", "Other"):
			self.assertIn(f'data-eapi="{label}"', page.html)
		self.assertIn(f"{REPO}/blob/master/internal/rebuild/required_use_test.go", page.links)
		self.assertIn("#test-matrix", page.links)
		self.assertIn("case-filter", page.ids)

	def test_chapter_review_matches_download(self):
		import csv
		import re
		from collections import Counter

		with (OUT / "pms-passages.tsv").open(encoding="utf-8", newline="") as stream:
			rows = list(csv.DictReader(stream, delimiter="\t"))
		page = self.pages["evidence.html"]
		self.assertIn("pms-review.html#review-prose-by-chapter", page.links)
		self.assertIn(f"covers {len(rows):,} of {len(rows):,} recorded passages", page.html)
		self.assertEqual({row["EAPI"] for row in rows}, {"7", "8", "9"})
		self.assertFalse(any(row["Scope"] == "Open" for row in rows))
		review = self.pages["pms-review.html"].html
		table = review.split('id="review-prose-by-chapter"', 1)[1].split("</table>", 1)[0]
		for chapter in range(2, 15):
			counts = Counter(row["Scope"] for row in rows if row["Section"].split(".")[0] == str(chapter))
			guest = sum(counts[key] for key in ("Guest", "Labels", "Userpriv", "PhaseAccess"))
			cells = [counts["Manager"], guest, counts["Author"], counts["Context"]]
			with self.subTest(chapter=chapter):
				self.assertGreater(sum(cells), 0)
				self.assertEqual(sum(cells), sum(counts.values()))
				row = table.split(f"<td>{chapter}. ", 1)[1].split("</tr>", 1)[0]
				self.assertEqual([int(n) for n in re.findall(r"<td\b[^>]*>(\d+)</td>", row)], cells)

	def test_review_downloads(self):
		self.assertIn("pms-review.html", self.pages["evidence.html"].links)
		for file in ("pms-prior.tsv", "pms-review.tsv", "pms-structures.tsv", "pms-variables.jsonl", "pms-cells.tsv", "pms-assertions.tsv", "pms-conditions.tsv",
			"pms-footnotes.tsv", "pms-prose.tsv", "pms-steps.tsv", "pms-passages.tsv", "pms-environments.txt", "pms-profile-inputs.jsonl", "pms-metadata.jsonl", "pms-metadata-results.json", "pms-use-deps.jsonl", "pms-use-dep-results.json", "pms-phase-order.jsonl", "pms-test-targets.json", "pms-saved-profiles.jsonl", "pms-saved-profile-results.json", "pms-command-status.jsonl", "pms-command-results.json", "library-destinations.tsv", "interactive-plans.tsv",
			"pms-run.jsonl", "pms-guest.txt", "pms-userpriv.txt"):
			self.assertIn(file, self.pages["evidence.html"].links)
			self.assertEqual((OUT / file).read_bytes(), (ROOT / "docs/compatibility" / file).read_bytes())

	def test_recorded_results(self):
		for name in ("index", "pms", "evidence"):
			self.assertIn("pms-results.html", self.pages[name + ".html"].links)
		for file in ("pms-run.jsonl", "pms-guest.txt", "pms-userpriv.txt", "pms-steps.tsv", "pms-passages.tsv", "pms-environments.txt", "pms-profile-inputs.jsonl", "pms-metadata.jsonl", "pms-metadata-results.json", "pms-use-deps.jsonl", "pms-use-dep-results.json", "pms-phase-order.jsonl", "pms-test-targets.json", "pms-saved-profiles.jsonl", "pms-saved-profile-results.json", "pms-command-status.jsonl", "pms-command-results.json", "library-destinations.tsv", "interactive-plans.tsv"):
			self.assertIn(file, self.pages["pms-results.html"].links)
		import csv
		with (OUT / "library-destinations.tsv").open() as stream:
			rows = list(csv.DictReader(stream, delimiter="\t"))
		self.assertEqual(len(rows), 27)
		for api in "789":
			values = [row for row in rows if row["EAPI"] == api]
			self.assertEqual(len({row["Case"] for row in values}), 9)
			for tool in ("Portage", "pkgcore"):
				self.assertEqual({row["Case"] for row in values if row[tool] != row["PMS"]}, {"empty-abi", "empty-map"})

	def test_worker_environments(self):
		import re
		log = (OUT / "pms-environments.txt").read_text()
		roots, shells = log.split("  EAPI 7 rejected on Bash 4.1.", 1)
		checks = re.findall(
			r"^.*default/linux/amd64/23\.0(\S*) \((split|merged) /usr,.*\n"
			r"  sys-apps/portage-.*\n  app-shells/bash-.*\n(?:  sys-apps/(openrc|systemd)-.*\n)?"
			r"  (\d+) global USE flags matched Portage\n  (\d+) installed records checked\n"
			r"  1145 required worker cases passed$", roots, re.M)
		self.assertEqual(checks, [
			("/split-usr/desktop", "split", "", "232", "1293"),
			("", "merged", "openrc", "153", "292"),
			("/systemd", "merged", "systemd", "155", "317"),
		])
		self.assertIn("378 required worker cases passed", shells)
		self.assertIn("759 required worker cases passed", shells)
		self.assertIn("EAPI 9 rejected on Bash 5.0.", shells)

	def test_interactive_plans(self):
		import csv
		with (OUT / "interactive-plans.tsv").open() as stream:
			rows = list(csv.DictReader(stream, delimiter="\t"))
		conditional = "cdinstall? ( interactive )"
		cases = {
			("-cdinstall", ""): "-",
			("-cdinstall", conditional): "-",
			("cdinstall", conditional): "I",
			("-cdinstall", "interactive"): "I",
		}
		self.assertEqual(len(rows), 12)
		for api in "789":
			values = [row for row in rows if row["EAPI"] == api]
			for tool in ("arise", "emerge"):
				self.assertEqual({(row["USE"], row["PROPERTIES"]): row[tool] for row in values}, cases)
			self.assertEqual({row["pmerge"] for row in values}, {"-"})

	def test_downloadable_matrix(self):
		import json
		from runpy import run_path
		from build import ROOT

		self.assertIn("test-matrix.json", self.pages["evidence.html"].links)
		matrix = json.loads((OUT / "test-matrix.json").read_text())
		self.assertEqual(matrix["schema"], 1)
		checks = run_path(str(ROOT / "scripts/check_compatibility.py"))["CHECKS"]
		self.assertCountEqual(
			[(track, pkg, case) for track, pkgs in checks.items() for pkg, cases in pkgs.items() for case in cases],
			[(row["track"], row["package"], row["case"]) for row in matrix["cases"]])
		for row in matrix["cases"]:
			self.assertIn(row["eapi"], (None, "7", "8", "9"))
			self.assertTrue((ROOT / row["source"]).is_file())
			self.assertEqual(bool(row["references"]), row["track"] == "pms" and row["eapi"] is not None)
			for ref in row["references"]:
				self.assertIn(ref["url"], self.pages["evidence.html"].links)

	def test_detailed_section_links(self):
		import json
		from build import section_summary
		from pms import detailed_sections

		rows = json.loads((OUT / "test-matrix.json").read_text())["cases"]
		for edition, count in (("7", 116), ("8", 116), ("9", 119)):
			expected = detailed_sections(edition)
			self.assertEqual(len(expected), count)
			linked = {ref["section"] for row in rows if row["eapi"] == edition and row["track"] == "pms"
				for ref in row["references"]}
			self.assertFalse(expected - linked, (edition, sorted(expected - linked)))
			self.assertIn(f"PMS {edition} ({count} of {count})", self.pages["evidence.html"].html)

		# A link to a parent, a duplicate or another edition cannot fill a gap.
		sample = [{"track": "pms", "eapi": "9", "references": [{"section": n} for n in ("12.1", "12.2", "12.2")]}]
		self.assertIn("PMS 9 (1 of 119)", section_summary(sample))
		self.assertIn("PMS 7 (0 of 116)", section_summary(sample))

	def test_worker_case_sections(self):
		from runpy import run_path
		from build import ROOT
		from pms import case_references

		manifest = run_path(str(ROOT / "scripts/check_compatibility.py"))
		page = self.pages["evidence.html"]
		for api in manifest["EAPIS"]:
			for case in manifest["worker_cases"](api):
				refs = list(case_references("internal/phaseproto", case, api))
				self.assertTrue(refs, case)
				for number, url in refs:
					self.assertIn(f'href="{url}">§{number}</a>', page.html, case)
			for case, section in (("SystemCommands", "12.1.1"), ("WorkerNamespace", "12.3.17"), ("HelperNamespace", "12.3.17")):
				self.assertIn(section, dict(case_references("internal/phaseproto", f"TestPMS{case}/{api}/example", api)))
			self.assertIn("8.1", dict(case_references("internal/resolve", f"TestPMSExactTransaction/{api}", api)))
			self.assertIn("8.1", dict(case_references("internal/planadapter", f"TestPMSPostBatch/{api}", api)))
			slot = "8.2.6.3" if api == "7" else "8.3.3"
			for case in ("SlotRanking", "RetiringSlots", "BindingSchedules"):
				self.assertEqual(set(dict(case_references("internal/planadapter", f"TestPMS{case}/{api}", api))), {"8.1", slot})
			restrict = "8.2.8" if api == "7" else "7.3.6"
			self.assertIn(restrict, dict(case_references("internal/rebuild", f"TestPMSPrivilegedTests/{api}", api)))
			refs = dict(case_references("internal/metadata", f"TestPMSCacheInheritance/{api}", api))
			self.assertIn("7.4", refs)
			self.assertEqual("14.3" in refs, api == "9")
			refs = dict(case_references("internal/integration", f"TestPMSMetadataCorpus/{api}/unset", api))
			self.assertIn("7.3.3" if api == "7" else "7.3.7", refs)
			refs = dict(case_references("internal/integration", f"TestPMSTreeReaders/{api}/stale", api))
			self.assertEqual("14.3" in refs, api == "9")
			self.assertIn("14.1", refs)
			for mode, section in (("implicit", "4.1"), ("hidden", "4.2"), ("empty-package", "4.3"), ("fallback", "4.4")):
				self.assertIn(section, dict(case_references("internal/integration", f"TestPMSRecipeTree/{api}/{mode}", api)))
			self.assertIn("4.4", dict(case_references("internal/integration", f"TestPMSMountedRepository/{api}/missing-master", api)))
			self.assertIn("4.4.4", dict(case_references("internal/moveinst", f"TestPMSTreeUpdates/{api}", api)))
			self.assertIn("4.4", dict(case_references("internal/integration", f"TestPMSTreeReaders/{api}/unsupported", api)))
			refs = dict(case_references("internal/portage", f"TestPMSProfileCorpus/{api}/USE/remove", api))
			self.assertEqual(set(refs), {"5.2.4", "5.3.1"})
			refs = dict(case_references("internal/portage", f"TestPMSProfileStacking/{api}", api))
			self.assertEqual(set(refs), {"5.3.1", "5.3.2"})
			if api != "7":
				for state in ("present", "absent"):
					refs = dict(case_references("cmd/arise", f"TestPMSRemovalTool/{api}/{state}", api))
					self.assertEqual(set(refs), {"8.1", "9.1.10", "9.1.11", "9.1.12", "9.1.13", "12.3.4"})
			src, restrict = ("8.2.10", "8.2.8") if api == "7" else ("7.3.2", "7.3.6")
			for case, expected in (("named-rename", {"4.4.2", src, restrict}), ("implicit-rename", {src}), ("arch-restrict", {src, restrict})):
				refs = dict(case_references("cmd/arise", f"TestPMSFetchRequests/{api}/{case}", api))
				self.assertEqual(set(refs), expected)
			for phase in ("pkg_setup", "src_test", "pkg_postrm", "pkg_postinst"):
				refs = dict(case_references("internal/integration/retry", f"TestPMSInterruptedUpgrade/{api}/{phase}", api))
				self.assertEqual(set(refs), {"9.2", "11.3"})
			for kind in ("arise", "portage", "prefix"):
				refs = dict(case_references("cmd/arise", f"TestPMSStandaloneHooks/{api}/{kind}", api))
				self.assertEqual(set(refs), {"8.1", "9.1", "9.1.3", "9.1.10", "9.1.11", "9.1.12", "9.1.13", "9.1.14", "11.2"})
			for case in ("upgrade", "downgrade-prefix"):
				refs = dict(case_references("internal/integration", f"TestPMSBatchExecution/{api}/{case}", api))
				self.assertEqual(set(refs), {"8.1", slot, "9.2", "12.3.4"})
			for pkg, name, sections in (
				("planadapter", "UsableProvider", {"8.1", "8.2.3"}),
				("integration", "BuildAvailability", {"8.1", "11.1.3", "12.3.4"}),
				("rebuild", "ArchitectureBinding", {slot, "11.1.1"}),
				("rebuild", "ConnectedVariables", {"11.1", "11.2"}),
				("rebuild", "CrossRootExclusion", {"8.1", "11.3"}),
			):
				self.assertEqual(set(dict(case_references(f"internal/{pkg}", f"TestPMS{name}/{api}", api))), sections)
			self.assertIn("12.2", dict(case_references("internal/integration", f"TestPMSPhaseExecution/{api}", api)))
			for mode, want in (("metadata", {"7.3.1"}), ("unset", {"5.3.2", "11.1"}), ("split", {"6", "11.2"})):
				refs = dict(case_references("internal/phaseproto", f"TestPMSWorkerStartup/{api}/{mode}", api))
				self.assertEqual(set(refs), want)
			for package, test, sections in (
				("internal/phaseproto", f"TestPMSWorkerEAPI/{api}/future", {"2.1", "7.3.1"}),
				("internal/phaseproto", f"TestPMSEAPIEvent/{api}", {"7.3.1"}),
				("internal/ebuild", f"TestPMSEAPIHeaders/{api}/opaque", {"7.3.1"}),
				("cmd/arise", f"TestPMSIndexBoundary/{api}", {"2.1", "7.3.1", "14.1"}),
			):
				self.assertEqual(set(dict(case_references(package, test, api))), sections)
			for case, expected in (
				("IdentityTransition/{}/binary/chain", {"4.4.4", "9.2", "11.1", "11.1.1", "11.1.3", "11.2"}),
				("IdentityTransition/{}/source/category", {"4.4.4", "9.2", "11.1", "11.1.1", "11.2"}),
				("ArchitecturePolicy/{}/restricted", {restrict, "9.1.8", "11.1.1"}),
			):
				self.assertEqual(set(dict(case_references("internal/rebuild", "TestPMS" + case.format(api), api))), expected)
			binary = dict(case_references("internal/rebuild", f"TestPMSBinaryStartup/{api}", api))
			self.assertEqual(set(binary), {"6", "11.1", "11.2"})
			required = list(case_references("internal/phaseproto", f"TestPMSPhaseRequiredUse/{api}/valid", api))
			self.assertEqual(required[0][0], "8.2.7" if api == "7" else "7.3.4")
		for edition, anchor in (
			("7", "800008.2.7"), ("7", "900009.1.5"), ("8", "900009.1.5"),
			("9", "13000012.3.8"), ("9", "13100012.3.9"),
		):
			self.assertIn(f"https://projects.gentoo.org/pms/{edition}/pms.html#x1-{anchor}", page.links)
		self.assertEqual(list(case_references("internal/phaseproto", "Unknown", "Other")), [])

	def test_build_command_sections(self):
		from pms import case_references

		for api in ("7", "8", "9"):
			for name, mode, expected in (
				("BuildEnvironment", "prefix", {"11.1", "11.1.3", "12.1.1"}),
				("BuildEnvironment", "categories", {"11.1"}),
				("PhaseVariables", "src_compile/native", {"11.1"}),
				("PhaseVariables", "pkg_preinst/prefix", {"11.1", "11.1.2", "11.1.3"}),
				("ResumedVariables", "ordered", {"11.1", "11.2"}),
				("LifecycleEnvironment", "replaced", {"11.1", "11.1.2"}),
				("PackageState", "split", {"11.2"}),
				("ListSemantics", "literal", {"12.3.13"}),
				("ListSemantics", "use-change", {"12.3.12"}),
				("VersionSemantics", "ordering", {"12.3.14", "3.3"}),
				("VersionSemantics", "separators", {"12.3.14"}),
				("InstallCommands", "library-prefix", {"11.1.3", "12.3.9"}),
				("InstallCommands", "terminal", {"12.3.1", "12.3.9"}),
				("InstallCommands", "destinations", {"12.3.10", "12.3.17"}),
				("InstallFailures", "fperms", {"12.3.1", "12.3.9"}),
				("InstallFailures", "exeinto", {"12.3.1", "12.3.10"}),
				("Output", "exit", {"12.3.5", "12.3.6"}),
				("Output", "diagnostic", {"6", "12.3.5"}),
				("Output", "partial", {"12.3.5"}),
				("NonfatalInvocation", "leading-dash", {"12.3.1"}),
				("UnpackBehavior", "status", {"12.3.1", "12.3.15"}),
				("UnpackBehavior", "deb-state", {"12.3.15", "12.3.17"}),
				("InstallDocs", "default", {"12.3.15", "12.3.17"}),
				("InstallDocs", "html-failure", {"12.3.1", "12.3.15"}),
				("EconfLayout", "cross", {"11.1", "12.3.8"}),
				("EconfContext", "readonly", {"12.3.8", "12.3.17"}),
				("EconfContext", "fatal-help", {"12.3.8", "12.3.1"}),
				("EmakeInvocation", "nonfatal", {"12.3.8", "12.3.1"}),
				("EmakeInvocation", "program", {"12.3.8"}),
				("LibdirLookup", "unset", {"12.3.15", "12.3.17"}),
			):
				case = f"TestPMS{name}/{api}/{mode}"
				self.assertEqual(set(dict(case_references("internal/phaseproto", case, api))), expected)

	def test_protection_case_sections(self):
		from pms import case_references

		for api in ("7", "8", "9"):
			for target in ("native", "prefix"):
				case = f"TestPMSProtection/{api}/{target}"
				refs = dict(case_references("internal/merge", case, api))
				self.assertEqual(set(refs), {"13.3.2", "13.3.3"})
			refs = dict(case_references("internal/rebuild", f"TestPMSPrefixConfigReset/{api}", api))
			self.assertEqual(set(refs), {"5.3.1", "5.3.2", "13.3.3"})
			refs = dict(case_references("internal/rebuild", f"TestPMSDirectMerge/{api}", api))
			self.assertEqual(set(refs), {"13.3.3", "13.4.1"})

	def test_rebuild_case_sections(self):
		from runpy import run_path
		from build import ROOT
		from pms import case_references

		manifest = run_path(str(ROOT / "scripts/check_compatibility.py"))
		package = "internal/rebuild"
		page = self.pages["evidence.html"]
		for case in manifest["CHECKS"]["pms"][package]:
			_, _, api = case.partition("/")
			if api not in manifest["EAPIS"]:
				continue
			refs = list(case_references(package, case, api))
			self.assertTrue(refs, case)
			row = page.html.split(f">{case}</a>", 1)[1].split("</tr>", 1)[0]
			for number, url in refs:
				self.assertIn(f'href="{url}">§{number}</a>', row, case)
		for edition, anchor in (("7", "780008.2.6.3"), ("8", "1030009.2"), ("9", "1000009.1.13")):
			self.assertIn(f"https://projects.gentoo.org/pms/{edition}/pms.html#x1-{anchor}", page.links)

	def test_metadata_section_renumbering(self):
		from pms import case_references

		for api, prop, runtime in (("7", "8.2.9", "7.3.3"), ("8", "7.3.5", "7.3.7"), ("9", "7.3.5", "7.3.7")):
			self.assertIn(prop, dict(case_references("internal/phaseproto", f"TestPMSProperties/{api}/live", api)))
			refs = dict(case_references("internal/walker", f"TestPMSCacheInvariance/{api}/legacy", api))
			self.assertEqual(set(refs), {"7.1", runtime, "14.2"})

	def test_group_sections(self):
		from pms import case_references

		for api in ("7", "8", "9"):
			refs = dict(case_references("internal/planvalidate", f"TestPMSFrozenLicense/{api}", api))
			self.assertEqual(set(refs), {"7.3", "8.2.1", "8.2.2", "8.2.3", "11.1.1"})
			refs = dict(case_references("internal/planadapter", f"TestPMSConditionalAlternative/{api}/all", api))
			self.assertEqual(set(refs), {"8.2.1", "8.2.2", "8.2.3"})

	def test_name_sections_by_edition(self):
		from pms import case_references

		for api in ("7", "8", "9"):
			base = f"https://projects.gentoo.org/pms/{api}/pms.html#x1-"
			keyword = ("3.1.8", base + "240003.1.8") if api == "9" else ("3.1.7", base + "230003.1.7")
			license_ref = ("3.1.7", base + "230003.1.7") if api == "9" else ("3.1.6", base + "220003.1.6")
			self.assertEqual(list(case_references("internal/ingest", f"TestPMSIndexLengths/{api}/keyword", api)), [keyword])
			self.assertEqual(list(case_references("internal/ingest", f"TestPMSIndexLengths/{api}/license", api)), [license_ref])
			self.assertIn(keyword, case_references("internal/resolve", f"TestPMSKeywordSelection/{api}", api))
			self.assertIn(license_ref, case_references("internal/walker", f"TestPMSCacheDeclarations/{api}/license", api))
			inherit = dict(case_references("internal/phaseproto", f"TestPMSMetadataInheritance/{api}", api))
			self.assertIn("10.2", inherit)
			self.assertIn("7.3", inherit)
			magic = dict(case_references("internal/phaseproto", f"TestPMSMagicEclassVariables/{api}", api))
			self.assertEqual(set(magic), {"7.4", "10.1"})
			check = dict(case_references("internal/packageinspect", f"TestPMSInspectRequiredUse/{api}", api))
			self.assertEqual(set(check), {"8.2.7" if api == "7" else "7.3.4", "11.1.1"})
			self.assertEqual("3.1.6" in inherit, api == "9")

	def test_edition_links(self):
		import re
		from runpy import run_path
		from build import ROOT
		from pms import case_references

		page = self.pages["evidence.html"]
		checks = run_path(str(ROOT / "scripts/check_compatibility.py"))["CHECKS"]["pms"]
		for package, cases in checks.items():
			for case in cases:
				match = re.search(r"/(?:EAPI-)?([789])(?:/|$)", case)
				if not match:
					continue
				api = match[1]
				refs = list(case_references(package, case, api))
				self.assertTrue(refs, (package, case))
				self.assertEqual(len(set(refs)), len(refs), case)
				row = page.html.split(f">{case}</a>", 1)[1].split("</tr>", 1)[0]
				for section, url in refs:
					self.assertIn(f"/pms/{api}/pms.html#x1-", url)
					self.assertNotIn("None", url)
					self.assertIn(f'href="{url}">§{section}</a>', row, case)
		for api in ("7", "8", "9"):
			for package, case in (("internal/rebuild", "QueryEAPI"), ("internal/installedquery", "QueryReadOrder")):
				refs = dict(case_references(package, f"TestPMS{case}/{api}", api))
				self.assertEqual(set(refs), {"2.1", "12.3.4"})
			order = dict(case_references("internal/portage", f"TestPMSProfileDecisionTable/{api}", api))
			self.assertEqual(set(order), {"5.2.12" if api == "9" else "5.2.11"})
			variables = dict(case_references("internal/portage", f"TestPMSProfileVariables/{api}", api))
			self.assertEqual(set(variables), {"5.2.4", "5.3.1", "5.3.2", "11.1", "11.1.1"})
			roots = dict(case_references("internal/portage", f"TestPMSProfileRoot/{api}", api))
			self.assertEqual(set(roots), {"3.1.5", "4.4", "5.2.1", "5.2.2", "5.2.3"})
			refs = dict(case_references("internal/vdb", f"TestPMSInventoryEAPIDamagedFields/{api}", api))
			self.assertEqual(set(refs), {"2.1"})
			refs = dict(case_references("internal/search", f"TestPMSInstalledSearchEAPI/{api}", api))
			self.assertEqual(set(refs), {"2.1"})
			for package, case in (("packageinspect", "TestPMSInspectCache"), ("search", "TestPMSSearchExpansion"),
					("walker", "TestPMSSourceReadOrder"), ("worldmaint", "TestPMSWorldEAPI")):
				refs = dict(case_references(f"internal/{package}", f"{case}/{api}", api))
				self.assertEqual(set(refs), {"2.1", "7.3.1", "14.1"} | ({"14.3"} if api == "9" else set()))
			refs = dict(case_references("internal/vdb", f"TestPMSInstalledNames/{api}", api))
			self.assertEqual(set(refs), {"3.1.1", "3.1.2"})
			for form in ("legacy", "standard"):
				refs = dict(case_references("internal/binpkg", f"TestPMSExtractionEAPI/{api}/{form}", api))
				self.assertEqual(set(refs), {"2.1"})
			for layout in ("merged", "split"):
				refs = dict(case_references("cmd/arise", f"TestPMSInfoGlobalUse/{api}/{layout}", api))
				self.assertEqual(set(refs), {"5.2.12" if api == "9" else "5.2.11", "5.3.2", "11.1.1"})
			for mode, section in (("inactive", "8.2.2"), ("alternative", "8.2.3")):
				refs = dict(case_references("internal/executor", f"TestPMSLicenseFiles/{api}/{mode}", api))
				self.assertEqual(set(refs), {"4.5", "7.3", section})
				self.assertIn("640007.3" if api == "9" else "620007.3", refs["7.3"])
			for name, mode, section in (("NamedMirrors", "root", "4.4.2"), ("UseDescriptions", "scope", "4.4.3"), ("LicensePaths", "inherit", "4.5")):
				row = page.html.split(f">TestPMS{name}/{api}/{mode}</a>", 1)[1].split("</tr>", 1)[0]
				self.assertIn(f">§{section}</a>", row)
			row = page.html.split(f">TestPMSProfileCatalogAliases/{api}</a>", 1)[1].split("</tr>", 1)[0]
			self.assertIn(">§4.4.1</a>", row)
			row = page.html.split(f">TestPMSProfileCatalog/{api}/missing</a>", 1)[1].split("</tr>", 1)[0]
			self.assertIn(">§4.4.1</a>", row)
			for case in (f"ProfileLists/{api}", f"PackageRuleRemoval/{api}", f"ProfilePolicy/{api}/remove-line",
					f"ProfilePolicy/{api}/remove-mask"):
				row = page.html.split(f">TestPMS{case}</a>", 1)[1].split("</tr>", 1)[0]
				self.assertIn(">§5.2.5</a>", row)
			mask_section = "5.2.12" if api == "9" else "5.2.11"
			self.assertIn(f">§{mask_section}</a>", row)
			row = page.html.split(f">TestPMSRepositoryMaskSelection/{api}/detached</a>", 1)[1].split("</tr>", 1)[0]
			self.assertIn(">§4.4</a>", row)
			self.assertIn(">§5.1</a>", row)
		for api, prefix in (("7", "8.2.6"), ("8", "8.3"), ("9", "8.3")):
			for test in ("TestPMSAtomGrammar", "TestPMSBinaryAtomGrammar", "TestPMSArchiveDependencies", "TestPMSArchiveGrammar",
					"TestPMSPlanAtomGrammar", "TestPMSMergeAtomGrammar", "TestPMSDoctorAtomGrammar", "TestPMSInspectAtomGrammar", "TestPMSRepairAtomGrammar"):
				row = page.html.split(f">{test}/{api}</a>", 1)[1].split("</tr>", 1)[0]
				self.assertIn(f">§{prefix}</a>", row)
				self.assertIn(f">§{prefix}.1</a>", row)
			for test in ("TestPMSProviderQueries", "TestPMSProviderRepair"):
				row = page.html.split(f">{test}/{api}</a>", 1)[1].split("</tr>", 1)[0]
				self.assertIn(f">§{prefix}.4</a>", row)
				self.assertEqual(f">§{prefix}.3</a>" in row, test == "TestPMSProviderQueries")
		for api, section in (("7", "8.2.6.1"), ("8", "8.3.1"), ("9", "8.3.1")):
			row = page.html.split(f">TestPMSVersionSelection/{api}</a>", 1)[1].split("</tr>", 1)[0]
			self.assertIn(f">§{section}</a>", row)
		for api, section in (("7", "8.2.6.2"), ("8", "8.3.2"), ("9", "8.3.2")):
			for test, case in (("BlockCorpus", "weak-self"), ("BlockExecution", "failed-upgrade")):
				row = page.html.split(f">TestPMS{test}/{api}/{case}</a>", 1)[1].split("</tr>", 1)[0]
				self.assertIn(f">§{section}</a>", row)
			row = page.html.split(f">TestPMSStrongBlockTransition/{api}</a>", 1)[1].split("</tr>", 1)[0]
			self.assertIn(f">§{section}</a>", row)
			row = page.html.split(f">TestPMSRepositoryCache/{api}</a>", 1)[1].split("</tr>", 1)[0]
			self.assertEqual(">§14.3</a>" in row, api == "9")

	def test_downgrade_sections(self):
		page = self.pages["evidence.html"]
		for api, anchor in (("7", "1030009.2"), ("8", "1030009.2"), ("9", "1050009.2")):
			row = page.html.split(f">TestPMSDowngradePlan/{api}</a>", 1)[1].split("</tr>", 1)[0]
			self.assertIn(f'https://projects.gentoo.org/pms/{api}/pms.html#x1-{anchor}">§9.2</a>', row)

	def test_release_history(self):
		newest = f"release-{VERSION}.html"
		self.assertIn(newest, self.pages["index.html"].links)
		self.assertIn(f"These commands work with Arise {VERSION}", self.pages["index.html"].html)
		self.assertIn(f"{REPO}/releases/tag/v{VERSION}", self.pages[newest].links)
		self.assertIn(newest, self.pages["releases.html"].links)
		from build import HISTORY
		for name, page in self.pages.items():
			if name.startswith("release-0.0."):
				version = name[8:-5]
				url = f"{REPO}/blob/{HISTORY}/docs/releases/{version}.md"
				self.assertIn(url, page.links)
				self.assertIn(f'content="0; url={url}"', page.html)
				self.assertIn("releases.html", page.links)
				self.assertNotIn(name, self.pages["releases.html"].links)
			elif name.startswith("release-"):
				self.assertIn(name, self.pages["releases.html"].links)
		for patch in range(5, 68):
			self.assertIn(f"release-0.0.{patch}.html", self.pages)

	def test_reference(self):
		page = self.pages["commands.html"]
		self.assertIn("python-cleaner", page.ids)
		self.assertIn("doctor", page.ids)
		self.assertIn("qfile", page.html)
		self.assertIn("arise installed --owner PATH...", page.html)
		self.assertIn("genlop", page.html)
		self.assertIn("&lt;atom|set&gt;", page.html)

	def test_recovery_and_benchmarks(self):
		self.assertIn("arise doctor rescue", self.pages["rescue.html"].html)
		self.assertIn("doctor portage", self.pages["rescue.html"].html)
		self.assertIn("Arise 0.0.66 and later", self.pages["rescue.html"].html)
		self.assertIn("recover plan-rollback", self.pages["rescue.html"].html)
		self.assertIn("original_capture", self.pages["rescue.html"].html)
		self.assertIn("21 package versions", self.pages["benchmarks.html"].html)
		self.assertIn("arise doctor llvm", self.pages["rescue.html"].html)
		self.assertIn("#check-llvm-and-clang-targets", self.pages["rescue.html"].links)
		self.assertIn("0.0.64", self.pages["rescue.html"].html)
		self.assertIn("Equivalent pretend plans", self.pages["benchmarks.html"].html)
		self.assertEqual(self.pages["index.html"].html.count('class="bar"'), 6)

	def test_world_recheck_uses_matched_samples(self):
		from statistics import median
		data = json.loads((ROOT / "docs/evidence/WORLD_ORDER_2026-12-17.json").read_text())
		self.assertEqual(data["arise_actions"] + data["arise_deferred"], data["portage_full"])
		for decoder in ("per_record", "per_worker"):
			samples = [r["ms"] for r in data["runs"] if r["round"] != data["warmup_round"] and r["decoder"] == decoder]
			self.assertEqual(len(samples), 5)
			self.assertEqual(median(samples), data["median_ms"][decoder])
			self.assertIn(f"{median(samples)/1000:.3f} s", self.pages["benchmarks.html"].html)

	def test_rollback_must_match_the_active_journal(self):
		from record_benchmarks import interruption_session
		data = json.loads((OUT / "assets/replays/source.json").read_bytes())
		interruption_session(data, "source")
		data["events"] = [(t, chunk.replace("Recovered operation-", "Recovered operation-0"))
			for t, chunk in data["events"]]
		with self.assertRaisesRegex(ValueError, "Recovered operation-"):
			interruption_session(data, "source")

	def test_dashboard_walkthroughs(self):
		for name in ("index.html", "dashboard.html"):
			page = self.pages[name]
			self.assertIn("dashboard-demos", page.ids)
			self.assertIn("sample packages, build times, and settings", page.html)
			self.assertEqual(len(page.videos), 13 if name == "index.html" else 5)
			for key, video in zip(("use", "conflict", "slots", "binary", "config"), page.videos[-5:], strict=True):
				base = "assets/dashboard/" + key
				self.assertEqual(video["src"], base + ".mp4")
				self.assertEqual(video["poster"], base + ".png")
				self.assertIn(video["aria-describedby"], page.ids)
				self.assertIn("demo-" + key, page.ids)
				self.assertIn(base + ".txt", page.links)
				for attr in ("controls", "playsinline", "muted"):
					self.assertIn(attr, video)
				self.assertNotIn("autoplay", video)
				self.assertEqual(video["preload"], "none")
				text = (OUT / (base + ".txt")).read_text()
				self.assertNotIn("\x1b", text)
				self.assertIn("--pretend", text)
				digest = hashlib.sha256(text.encode()).hexdigest()
				self.assertIn(b"sha256:" + digest.encode(), (OUT / video["src"]).read_bytes())
				if key == "use":
					self.assertIn("3 (+2)", text)
					self.assertIn("app-misc/avif-codec-1", text)
					self.assertIn("Review package.use", text)
					self.assertNotIn("app-misc/pixels-1", text.split("[u]")[1].split("[y]")[0])
				elif key == "conflict":
					for phrase in ("Option 1/2   2 builds", "Option 2/2   1 build", "app-misc/viewer:0 -video"):
						self.assertIn(phrase, text)
					self.assertIn("compare USE fixes", text.split("[u]")[-1])
					self.assertNotIn("printf", text)
				elif key == "slots":
					self.assertIn("app-misc/render:1/1=", text)
					self.assertIn("Slot 2   Subslot 2", text)
					self.assertIn("required by app-misc/studio-1", text.split("[d]")[-1])
				elif key == "binary":
					for phrase in ("+ jpeg", 'CFLAGS (installed)', '- "-O3"', '+ "-O2"', 'Keep the source build'):
						self.assertIn(phrase, text)
				else:
					draft = text.split("[u]")[-1]
					self.assertIn("port=8080", text)
					self.assertNotIn("port=8080", draft)
					for setting in ("port=9090", "workers=4", "compression=yes"):
						self.assertIn(setting, draft)

	def test_benchmark_replays(self):
		from record_benchmarks import recording_digest, recordings, transcript
		clips = list(recordings(OUT / "assets/replays"))
		self.assertEqual([name for name, *_ in clips], ["arise", "portage", "pkgcore", "source", "binary", "recovery", "world", "repair"])
		for page in (self.pages["index.html"], self.pages["benchmarks.html"]):
			videos = [v for v in page.videos if v["src"].startswith("assets/replays/")]
			self.assertEqual(len(videos), 8)
			self.assertEqual(page.html.count('class="films"'), 4)
			self.assertEqual(page.html.count('data-play>Play together'), 3)
			for speed in ("1", "0.5", "0.25"):
				self.assertIn(f'data-rate="{speed}"', page.html)
			for log in ("search", "plan", "source", "binary", "recovery", "world", "repair"):
				self.assertIn(f"assets/replays/{log}.json", page.links)
			for (name, version, sessions, chapters), video in zip(clips, videos, strict=True):
				base = "assets/replays/" + name
				if name in ("arise", "portage", "pkgcore"):
					self.assertIn(f"<strong>{version.replace('arise ', 'Arise ')}</strong>", page.html)
				self.assertEqual(video["src"], base + ".mp4")
				self.assertEqual(video["poster"], base + ".png")
				self.assertIn("controls", video)
				self.assertIn("playsinline", video)
				self.assertNotIn("autoplay", video)
				self.assertEqual(video["preload"], "none")
				self.assertIn(video["aria-describedby"], page.ids)
				self.assertIn(f"film-{name}", page.ids)
				self.assertIn("muted", video)
				self.assertIn(base + ".txt", page.links)
				text = (OUT / (base + ".txt")).read_text()
				self.assertNotIn("\x1b", text)
				for events in sessions:
					self.assertIn(transcript(events), text)
				for label, start in chapters:
					self.assertIn(f'data-seek="{start:.4f}">{label}</button>', page.html)
				media = (OUT / video["src"]).read_bytes()
				self.assertIn(b"sha256:" + recording_digest(version, sessions).encode(), media)
				if name == "recovery":
					self.assertIn("emerge exit 1", text)
					self.assertIn("Invalid atom", text)
					self.assertNotIn("arise doctor", text)
					full = json.loads((OUT / (base + ".json")).read_bytes())
					raw = transcript(full["events"])
					self.assertLess(raw.index("emerge exit 1"), raw.index("emerge exit 0"))
				elif name in ("world", "repair"):
					self.assertNotIn("emerge", text)
					self.assertIn("arise exit 0", text)
					self.assertIn("Partial @world update: deferred 13 actions", text)
					if name == "repair":
						self.assertIn("18 invalid dependency fields in 8 packages", text)
						self.assertLess(text.index("No invalid records found"), text.index("time arise"))
				else:
					for line in text.splitlines():
						if line.startswith("real  "):
							self.assertIn(line[6:], page.html)

	def test_pacing_aligns_enter_and_preserves_response_times(self):
		from record_benchmarks import KEY_US, exchanges, paced_sessions
		for name in ("search", "plan"):
			data = json.loads((OUT / f"assets/replays/{name}.json").read_bytes())
			originals = list(data["sessions"].values())
			paced, _ = paced_sessions(originals)
			def commands(events):
				stream = exchanges([event for event in events if event[1]])
				next(stream)
				return list(stream)
			groups = list(zip(*(commands(events) for events in paced), strict=True))
			for group in groups:
				self.assertEqual(len({typing[0][0] for typing, _ in group}), 1)
				self.assertEqual(len({typing[-1][0] for typing, _ in group}), 1)
				self.assertEqual(len({response[0][0] for _, response in group}), 1)
			self.assertEqual(len({events[-1][0] for events in paced}), 1)
			for original, aligned in zip(originals, paced):
				for (_, before), (typing, after) in zip(commands(original), commands(aligned), strict=True):
					self.assertGreaterEqual(KEY_US, 80000)
					self.assertTrue(all(b[0] - a[0] >= KEY_US for a, b in zip(typing, typing[1:])))
					self.assertEqual([(t-before[0][0], s) for t, s in before],
						[(t-after[0][0], s) for t, s in after])

	def test_measurements_reverse_order_and_reject_bad_results(self):
		from unittest.mock import patch
		from subprocess import CompletedProcess
		from record_benchmarks import commands, samples
		batch = commands("search")
		seen = []
		def measure(args, **kwargs):
			seen.append(args[0])
			name = args[-1].strip("*")
			return CompletedProcess(args, 0, stdout="cat/" + name + "\n")
		with patch("record_benchmarks.subprocess.run", side_effect=measure):
			rows = samples("search", batch)
		self.assertEqual(len(rows), 6)
		self.assertEqual(seen[::3], (list(batch) + list(reversed(batch))) * 3)
		for bad in ("", "cat/firefox\ncat/firefox\n", "cat/unrelated\n"):
			def mismatch(args, **kwargs):
				result = measure(args)
				if args[0] == "arise":
					result.stdout = bad
				return result
			with patch("record_benchmarks.subprocess.run", side_effect=mismatch), self.assertRaises(ValueError):
				samples("search", batch)

	def test_interruption_rejects_wrong_phase_or_status(self):
		from record_benchmarks import interruption_session
		for name in ("source", "binary"):
			data = json.loads((OUT / f"assets/replays/{name}.json").read_bytes())
			with self.assertRaises(ValueError):
				interruption_session(data, "binary" if name == "source" else "source")
			data["commands"][0][2] = 0
			with self.assertRaises(ValueError):
				interruption_session(data, name)

	def test_chart_also_displays_slower_arise_results(self):
		from unittest.mock import patch
		from build import chart
		with patch("build.BENCHMARKS", "| Test | 6 ms | 1 ms | 3 ms |"):
			html = chart("Example", "Test", (1, 2, 3))
			self.assertNotIn("faster", html)
			self.assertIn("2.0×</strong> as long", html)
			self.assertEqual(html.count('class="bar"'), 3)

	def test_chart_medians_match_recorded_samples(self):
		from statistics import median
		data = json.loads((ROOT / "docs/evidence/RECHECK_2026-12-20.json").read_bytes())
		for name, row, tool in (("search", "Three searches, 10 names", "pquery"), ("plan", "Pinned plan, 41 packages", "pmerge")):
			capture = json.loads((OUT / f"assets/replays/{name}.json").read_bytes())
			self.assertEqual(data["versions"][name], capture["versions"])
			samples = data[name][1:]
			self.assertEqual(len(samples), 5)
			times, _ = benchmark_values(row, (1, 2, 3))
			for label, value in zip(("arise", tool, "emerge"), times):
				self.assertAlmostEqual(value, median(sum(r[label]) for r in samples))
		self.assertNotIn("132-action", self.pages["index.html"].html)
		self.assertNotIn("14.37×", self.pages["benchmarks.html"].html)

	def test_replay_rejects_mismatched_terminal(self):
		from record_benchmarks import recovery_session, verify_session
		for name in ("search", "plan"):
			data = json.loads((OUT / f"assets/replays/{name}.json").read_bytes())
			data["runs"]["arise"][0]["rows"][0][0] -= 1
			with self.assertRaisesRegex(ValueError, "Terminal output mismatch"):
				verify_session(data)
		for fault in ("missing failure", "different retry", "false success", "missing diagnosis", "out of order"):
			with self.subTest(fault=fault):
				data = json.loads((OUT / "assets/replays/recovery.json").read_bytes())
				if fault == "missing failure":
					data["commands"][0][2] = 0
				elif fault == "different retry":
					retry = next(row for row in data["commands"] if "> after" in row[1])
					retry[1] = retry[1].replace("@world", "@system")
				elif fault == "false success":
					data["events"][-1][1] = ""
				elif fault == "missing diagnosis":
					for event in data["events"]:
						event[1] = event[1].replace("LLVM_MAJOR", "OTHER")
				else:
					data["events"].reverse()
				with self.assertRaises(ValueError):
					recovery_session(data)

	def test_world_rejects_changed_commands_and_hidden_deferrals(self):
		from record_benchmarks import arise_world_session
		for name in ("world", "repair"):
			for old, new in (("time arise", "time emerge"), ("deferred 13", "deferred 0")):
				raw = (OUT / f"assets/replays/{name}.json").read_text()
				data = json.loads(raw.replace(old, new))
				with self.assertRaises(ValueError):
					arise_world_session(data, repair=name == "repair")

	def test_replay_rejects_bad_evidence(self):
		from record_benchmarks import verify
		for name in ("search", "plan"):
			for fault in ("time", "failure", "missing", "duplicate", "different"):
				with self.subTest(name=name, fault=fault):
					runs = json.loads((OUT / "assets/replays" / (name + ".json")).read_bytes())["runs"]
					first = runs["arise"][0]
					if fault == "time":
						first["end_us"] = first["rows"][-1][0] - 1
					elif fault == "failure":
						first["exit_code"] = 1
					elif fault == "missing":
						first["rows"].pop()
					elif fault == "duplicate":
						first["rows"].append(first["rows"][-1])
					else:
						first["rows"][0][1] = "cat/other-1"
					with self.assertRaises(ValueError):
						verify(name, runs)

	def test_home_tagline(self):
		intro = self.pages["index.html"].html.split("</h1>", 1)[1].split("</section>", 1)[0]
		self.assertIn("Make easy things trivial. Make hard things possible.", intro)

	def test_home_goals_and_rescue_shortcuts(self):
		home = self.pages["index.html"]
		_, values = benchmark_values("Pinned plan, 41 packages", (1, 3))
		for value in values:
			self.assertEqual(home.html.count(value), 2)
		for key in ("speed", "safety", "rescue"):
			self.assertIn("#" + key, home.links)
		self.assertIn("rescue.html#get-arise-without-emerge", home.links)
		self.assertIn("rescue.html#apply-a-reviewed-repair", home.links)
		self.assertIn("rescue.html#preview-a-rollback", home.links)
		self.assertIn("test-lanes.html#small-server-world-update", home.links)
		self.assertIn("rescue.html", self.pages["commands.html"].links)
		guide = self.pages["rescue.html"]
		self.assertIn("sha256sum -c - &amp;&amp;", guide.html)
		self.assertIn(f"{REPO}/releases/download/v0.1.15/arise-bin-0.1.15-linux-amd64.tar.xz", guide.links)
		self.assertIn("bb8fbd9cde69a37cb622b8499275cabe00544f3650f1d0538dfa97e2ce106bff arise-bin-0.1.15-linux-amd64.tar.xz", guide.html)
		# Every copy button on the landing page must be safe for diagnosis.
		commands = {line for block in home.html.split("<pre><code>")[1:]
			for line in block.split("</code>")[0].splitlines()}
		self.assertEqual(commands, {
			"arise doctor rescue", "arise doctor portage", "arise doctor vdb",
			"arise doctor deps", "arise recover status",
			"ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise doctor rescue",
		})

	def test_stuck_update_walkthrough(self):
		for source in ("index.html", "install.html", "rescue.html"):
			self.assertIn("stuck-updates.html", self.pages[source].links)
		guide = self.pages["stuck-updates.html"]
		self.assertIn("rescue.html#guided-repair", guide.links)
		self.assertIn("Arise 0.1.0 and later", self.pages["rescue.html"].html)
		self.assertIn("rescue.html#apply-a-reviewed-repair", guide.links)
		self.assertIn("rescue.html#start-when-emerge-cannot-run", guide.links)
		self.assertIn("arise solve --no-removals --no-downgrades @world", guide.html)
		self.assertIn("arise doctor package-policy", guide.html)
		self.assertIn("--save-plan world-review-1 @world", guide.html)
		self.assertIn("--approve-plan world-review-1 @world", guide.html)
		self.assertLess(guide.html.index("--approve-plan world-review-1"), guide.html.index("emerge --pretend"))
		self.assertIn("emerge --pretend", guide.html)
		# Every preformatted block gets a one-click copy button.
		for block in guide.html.split("<pre>")[1:]:
			self.assertNotIn("--approve-plan", block.split("</pre>")[0])

	def test_document_markup_and_links(self):
		html = render("docs/history.md", '<script>alert(1)</script>\n\n[Guide](rescue.md#verify-a-recovery-set)')
		self.assertNotIn("<script>", html)
		self.assertIn('href="rescue.html#verify-a-recovery-set"', html)
		with self.assertRaises(ValueError):
			render("README.md", "[missing](docs/absent-file.md)")


if __name__ == "__main__":
	unittest.main()
