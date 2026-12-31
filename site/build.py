"""Build static GitHub Pages content using only the checked-in project docs."""
import csv
import json
import math
import posixpath
import re
import shutil
from html import escape
from pathlib import Path
from runpy import run_path
from string import Template

from markdown_it import MarkdownIt

from differences import difference_matrix, header_matrix, profile_matrix
from pms import case_references, detailed_sections
from record_benchmarks import recordings, transcript

SITE = Path(__file__).resolve().parent
ROOT = SITE.parent
OUT = SITE / "_site"
REPO = "https://github.com/airencracken/arise"
# Keep published bookmarks working without shipping obsolete instructions.
HISTORY = "a12aca0fb283224fdefaf54555299e78e5b8f25f"
REVIEW_FILES = (
	"pms-prior.tsv", "pms-review.tsv", "pms-structures.tsv", "pms-variables.jsonl",
	"pms-cells.tsv", "pms-assertions.tsv", "pms-conditions.tsv", "pms-footnotes.tsv",
	"pms-prose.tsv", "pms-steps.tsv", "pms-passages.tsv", "pms-environments.txt", "pms-profile-inputs.jsonl", "pms-metadata.jsonl", "pms-metadata-results.json",
	"pms-use-deps.jsonl", "pms-use-dep-results.json", "pms-phase-order.jsonl", "pms-test-targets.json",
	"pms-saved-profiles.jsonl", "pms-saved-profile-results.json", "pms-command-status.jsonl", "pms-command-results.json",
	"library-destinations.tsv", "interactive-plans.tsv", "pms-run.jsonl", "pms-guest.txt", "pms-userpriv.txt",
)
VERSION = re.search(r"^PROJECT_VERSION := ([\d.]+)$", (ROOT / "Makefile").read_text(), re.M)[1]
README = (ROOT / "README.md").read_text()
BENCHMARKS = (ROOT / "docs/performance-results.md").read_text()
GUIDES = {
	"docs": ("Start here", "docs/README.md"),
	"json": ("JSON output", "docs/json.md"),
	"install": ("Installation", "README.md"),
	"stuck-updates": ("Stuck updates", "docs/stuck-updates.md"),
	"rescue": ("Recovery guide", "docs/rescue.md"),
	"tools": ("Tool equivalents", "docs/tool-equivalents.md"),
	"config": ("Configuration", "docs/configuration-layout.md"),
	"profile": ("Profiles", "docs/profile-inspection.md"),
	"dashboard": ("Terminal dashboard", "docs/dashboard.md"),
	"history": ("Package history", "docs/history.md"),
	"evidence": ("Compatibility and recovery", "COMPATIBILITY.md"),
	"pms": ("PMS conformance", "docs/compatibility/PMS.md"),
	"research": ("Research and findings", "docs/research.md"),
	"differences": ("Tool disagreements", "docs/compatibility/DIFFERENCES.md"),
	"compatibility": ("Portage compatibility", "docs/compatibility/PORTAGE_COMPATIBILITY_MATRIX.md"),
	"bugs": ("Bug reports", "docs/bug-report.md"),
}
NAV = {"docs": "Docs", "commands": "Commands", "rescue": "Rescue", "benchmarks": "Benchmarks", "releases": "Releases"}
ARTICLES = {**GUIDES, "pms-results": ("PMS test results", "docs/compatibility/PMS_RESULTS.md"), "pms-review": ("Conformance review", "docs/compatibility/PMS_REVIEW.md"), "source-downloads": ("Source download audit", "docs/compatibility/PMS_FETCH.md"), "interrupted-upgrades": ("Interrupted upgrade audit", "docs/compatibility/PMS_RETRY.md"), "standalone-removal": ("Standalone removal audit", "docs/compatibility/PMS_REMOVE.md"), "block-operators": ("Block operator audit", "docs/compatibility/PMS_BLOCK.md"), "installed-state": ("Installed state audit", "docs/compatibility/PMS_STATE.md"), "phase-environment": ("Phase environment audit", "docs/compatibility/PMS_ENV.md"), "profile-policy": ("Profile policy audit", "docs/compatibility/PMS_PROFILE.md"), "use-audit": ("USE assertion audit", "docs/compatibility/PMS_USE.md"), "eapi-audit": ("EAPI audit", "docs/compatibility/PMS_EAPI.md"), "tree-audit": ("Repository layout audit", "docs/compatibility/PMS_TREE.md"), "profile-stacking": ("Profile stacking audit", "docs/compatibility/PMS_STACK.md"), "benchmarks": ("Benchmarks", "docs/performance-results.md"), "releases": ("Releases", "docs/releases/README.md")}
ARTICLES.update({
	"rescue-lab": ("Reproduce a dependency problem", "docs/testing/RESCUE_LAB.md"),
	"test-lanes": ("Test execution lanes", "docs/testing/TEST_LANES.md"),
})
for path in (ROOT / "docs/releases").glob("[0-9]*.md"):
	ARTICLES["release-" + path.stem] = ("Arise " + path.stem, path.relative_to(ROOT).as_posix())
ROUTES = {path: name + ".html" for name, (_, path) in ARTICLES.items()}
SAMPLES = ("docs/evidence/workstation-previews.csv", "docs/evidence/locked-checks.csv")
for sample in SAMPLES:
	ROUTES[sample] = posixpath.basename(sample)


def section(start, end):
	return ("\n" + README).split("\n" + start + "\n", 1)[1].split("\n" + end + "\n", 1)[0]


def link(source, href):
	if href.startswith(("https://", "http://", "mailto:", "#")):
		return href
	name, sep, fragment = href.partition("#")
	path = posixpath.normpath(posixpath.join(posixpath.dirname(source), name))
	if path == "README.md" and fragment and fragment not in ("install", "use"):
		return REPO + "/blob/master/" + path + sep + fragment
	if posixpath.dirname(path) == "docs/compatibility" and posixpath.basename(path) in (
			*REVIEW_FILES, "phase-variables.json", "manager-handoff.json", "pkgcore-handoff.json"):
		return posixpath.basename(path)
	if path in ROUTES:
		return ROUTES[path] + sep + fragment
	if not (ROOT / path).resolve().is_relative_to(ROOT) or not (ROOT / path).exists():
		raise ValueError(f"Unresolved link in {source}: {href}")
	kind = "tree" if (ROOT / path).is_dir() else "blob"
	return f"{REPO}/{kind}/master/{path}{sep}{fragment}"


def render(source, text, contents=False):
	md = MarkdownIt("commonmark", {"html": False}).enable("table")
	tokens = md.parse(text)
	sections = {}
	for i, token in enumerate(tokens):
		if token.type == "heading_open":
			title = tokens[i + 1].content.lower().replace(" ", "-")
			anchor = re.sub(r"[^\w-]", "", title)
			token.attrSet("id", anchor)
			if token.tag == "h2":
				sections["#" + anchor] = tokens[i + 1].content
		for child in token.children or []:
			if child.type == "link_open":
				child.attrSet("href", link(source, child.attrGet("href")))
	html = md.renderer.render(tokens, md.options, {})
	if contents and sections:
		jumps = "".join(f'<a href="{key}">{escape(label)}</a>' for key, label in sections.items())
		nav = f'<nav class="jumps" aria-label="On this page">{jumps}</nav>'
		html = html.replace("<h2 ", nav + "<h2 ", 1)
	return html.replace("<table>", '<div class="table" tabindex="0"><table>').replace("</table>", "</table></div>")


def benchmark_values(row, indices):
	line = next(line for line in BENCHMARKS.splitlines() if line.startswith("| " + row + " |"))
	cells = [s.strip() for s in line.strip("|").split("|")]
	values = [cells[i].removeprefix("emerge ") for i in indices]
	times = [float(value.split()[0].replace(",", "")) for value in values]
	if any(value.split()[1:] != values[0].split()[1:] for value in values) or not all(math.isfinite(t) and t > 0 for t in times):
		raise ValueError(f"Recheck the benchmark units or comparison for {row}")
	return times, values


def chart(label, row, indices):
	times, values = benchmark_values(row, indices)
	bars = ""
	for name, time, value in zip(("Arise", "pkgcore", "emerge"), times, values):
		bars += f'<div class="bar"><span>{name}</span><i style="width:{time/max(times):.3%}"></i><b>{escape(value)}</b></div>'
	ratio = times[2] / times[0]
	if round(ratio, 1) == 1:
		comparison = "Similar to emerge"
	elif ratio > 1:
		comparison = f"<strong>{ratio:.1f}×</strong> faster than emerge"
	else:
		comparison = f"<strong>{1/ratio:.1f}×</strong> as long as emerge"
	return f'<div><h3>{label}</h3>{comparison}{bars}</div>'



def replays():
	titles = {"arise": "Arise", "portage": "Portage", "pkgcore": "pkgcore",
		"source": "Source install", "binary": "Binary install", "recovery": "emerge · exit 1",
		"world": "Arise · partial plan", "repair": "Arise · metadata repair"}
	rows = (
		("Search and dependency planning", ("arise", "portage", "pkgcore"),
			"Watch the three tools start each task together. Bash shows elapsed time. Use full screen or the transcripts for detail."),
		("Recover an interrupted install", ("source", "binary"),
			"We killed a test build after it wrote the second package. Watch Arise roll it back and resume the two remaining installs."),
		("One broken workstation, two world previews", ("recovery", "world"),
			"Jump to Details to see emerge stop on an invalid LLVM dependency and Arise propose 142 actions with 13 deferred. Both previews used copies of the same damaged records. System load varied, so compare the plans here and use the timing trials for speed."),
		("Repair the records with Arise alone", ("repair",),
			"Arise finds 18 invalid fields, previews a repair from a trusted snapshot, and applies the reviewed plan. It checks the database and plans @world again without calling emerge. Eight packages still need rebuilding."),
	)
	clips = {key: (version, sessions, chapters) for key, version, sessions, chapters in recordings(SITE / "assets/replays")}
	groups = []
	for heading, names, description in rows:
		figures = []
		chapters = clips[names[0]][2]
		for name in names:
			version, sessions, jumps = clips[name]
			if jumps != chapters:
				raise ValueError(f"Unaligned playback chapters for {name}")
			base = f"assets/replays/{name}"
			text = "\n\n".join(transcript(events) for events in sessions)
			(OUT / (base + ".txt")).write_text(version + "\n\n" + text + "\n")
			title = titles[name]
			if len(names) == 3:
				title = escape(version.replace("arise ", "Arise ", 1))
				times = re.findall(r"^real  ([0-9]+\.[0-9]{3}) s$", text, re.M)
				caption = "".join(f"<span>{label} {value} s</span>" for label, value in zip(
					("Firefox", "Chromium", "Thunderbird", "Plan"), times, strict=True))
				logs = '<a href="assets/replays/search.json">Search log</a><a href="assets/replays/plan.json">Plan log</a>'
			else:
				caption = escape(version)
				label = "Full log including Portage retry" if name == "recovery" else "Recording log"
				logs = f'<a href="{base}.json">{label}</a>'
			figures.append(f"""<figure id="film-{name}">
				<strong>{title}</strong>
				<video controls muted playsinline preload="none" width="1440" height="864" poster="{base}.png"
					aria-label="{title}" aria-describedby="{name}-summary" src="{base}.mp4">
					<a href="{base}.mp4">Download {title}</a>
				</video>
				<figcaption>
					<div id="{name}-summary">{caption}</div>
					<div><a href="{base}.txt">Transcript</a><a href="{base}.mp4">MP4</a>{logs}</div>
				</figcaption>
			</figure>""")
		buttons = "".join(f'<button data-seek="{stamp:.4f}">{label}</button>' for label, stamp in chapters)
		label = "Play together" if len(names) > 1 else "Play"
		groups.append(f"""<section class="replays" aria-label="{heading}">
			<h3>{heading}</h3><p class="note">{description}</p>
			<div class="replay-controls" hidden>
				<div role="group" aria-label="Playback">
					<button data-play>{label}</button><button data-pause>Pause</button>
				</div>
				<div role="group" aria-label="Play from chapter">{buttons}</div>
				<div role="group" aria-label="Playback speed">Speed
					<button data-rate="1">1×</button><button data-rate="0.5">½×</button><button data-rate="0.25">¼×</button>
				</div>
			</div>
			<div role="status"></div>
			<div class="films">{"".join(figures)}</div>
		</section>""")
	return "".join(groups)


def walkthroughs():
	clips = []
	for name, title, summary in [
		("use", "What does one USE flag add?",
			"Turn on AVIF support, inspect the two extra builds, undo the change, and stage it for review."),
		("conflict", "Keep video or skip a build?",
			"Compare two verified USE fixes, try disabling video in memory, and undo the change."),
		("slots", "Can the old slot go?",
			"Check why Studio still needs slot 1 even with slot 2 installed. Preview the effect of removing just that version."),
		("binary", "What would a binary change?",
			"Inspect a local archive. It adds JPEG support and uses a different optimization level. Check what information is missing."),
		("config", "Keep your port and add compression",
			"Compare both files in dispatch-conf and pick one new setting. The preview keeps port 9090 and four workers."),
	]:
		base = f"assets/dashboard/{name}"
		clips.append(f"""<section class="replays" id="demo-{name}">
			<h3>{title}</h3>
			<p class="note" id="demo-{name}-summary">{summary}</p>
			<figure>
				<video controls muted playsinline preload="none" width="1440" height="864" poster="{base}.png"
					aria-label="{title}" aria-describedby="demo-{name}-summary" src="{base}.mp4">
					<a href="{base}.mp4">Download {title}</a>
				</video>
				<figcaption><div><a href="{base}.txt">Transcript</a><a href="{base}.mp4">MP4</a></div></figcaption>
			</figure>
			<div class="replay-controls" hidden>
				<div role="group" aria-label="Playback">
					<button data-play>Play</button><button data-pause>Pause</button>
				</div>
				<div role="group" aria-label="Playback speed">Speed
					<button data-rate="1">1×</button><button data-rate="0.5">½×</button><button data-rate="0.25">¼×</button>
				</div>
			</div>
			<div role="status"></div>
		</section>""")
	return f"""<section id="dashboard-demos">
		<h2>Watch the dashboard in action</h2>
		<p>These recordings use <code>--pretend</code> on an isolated system with sample packages, build times, and settings.
		Each step pauses so you can read the result.</p>
		<div class="walkthroughs">{"".join(clips)}</div>
	</section>"""


def home():
	plan = "Pinned plan, 41 packages"
	_, values = benchmark_values(plan, (1, 3))
	charts = [
		chart("Three package searches", "Three searches, 10 names", (1, 2, 3)),
		chart("41-package plan", plan, (1, 2, 3)),
	]
	return Template((SITE / "home.html").read_text()).substitute(
		version=VERSION, plan_time=escape(values[0]), emerge_time=escape(values[1]), charts="".join(charts),
		replays=replays(), walkthroughs=walkthroughs())


def commands():
	help_go = (ROOT / "cmd/arise/help.go").read_text()
	entries = {}
	for name, fields in re.findall(r'^\s*"([\w-]+)":\s*\{(.+)\},$', help_go, re.M):
		entries[name] = json.loads("[" + fields + "]")
	order = help_go.split("var commandOrder = []string{", 1)[1].split("}", 1)[0]
	if not entries or set(entries) != set(re.findall(r'"([\w-]+)"', order)):
		raise ValueError("Could not read every command in cmd/arise/help.go")
	example_go = (ROOT / "cmd/arise/examples.go").read_text()
	examples = {}
	for name, fields in re.findall(r'^\s*"([\w-]+)":\s*\{(.+)\},$', example_go, re.M):
		examples[name] = [("Example", cmd) for cmd in json.loads("[" + fields + "]")]
	if set(examples) != set(entries):
		raise ValueError("Missing command examples")
	for line in (ROOT / GUIDES["tools"][1]).read_text().splitlines():
		if not line.startswith("| ") or "| `arise " not in line:
			continue
		task, usage = line.strip("| ").split(" | ", 1)
		for name in re.findall(r"\barise ([\w-]+)", usage):
			if name in entries:
				item = (task.replace("`", ""), usage.replace("`", "").replace(r"\|", "|"))
				if item not in examples[name]:
					examples[name].append(item)
	items = []
	for name, (usage, summary) in sorted(entries.items()):
		rows = "".join(f'<dt>{escape(task)}</dt><dd><code>{escape(cmd)}</code></dd>' for task, cmd in examples.get(name, []))
		items.append(f'''<details id="{name}">
			<summary><b>{name}</b><span>{escape(summary)}</span></summary>
			<pre><code>{escape(usage)}</code></pre>
			{f"<dl>{rows}</dl>" if rows else ""}
			<a href="#{name}">Link to {name}</a>
		</details>''')
	return f'''<div class="wrap reference">
		<h1>Command reference</h1>
		<p>Browse all {len(entries)} commands from <code>arise help</code>. Brackets show optional arguments. Replace placeholders before running a command.</p>
		<div id="filter" hidden>
			<label for="command-filter">Filter by command, option, or Gentoo tool</label>
			<input id="command-filter" type="search" placeholder="Try doctor, --owner, or genlop" autocomplete="off">
			<p role="status"></p>
		</div>
		{"".join(items)}
	</div>'''


def links(items, selected):
	return "".join('<a href="' + key + '.html"' + (' aria-current="page"' if key == selected else '') +
		'>' + escape(title) + '</a>' for key, title in items.items())


def section_summary(manifest):
	totals = []
	for edition in ("7", "8", "9"):
		expected = detailed_sections(edition)
		linked = {ref["section"] for row in manifest if row["track"] == "pms" and row["eapi"] == edition
			for ref in row["references"]}
		totals.append(f"PMS {edition} ({len(expected & linked)} of {len(expected)})")
	return ", ".join(totals)


def case_matrix():
	checks = run_path(str(ROOT / "scripts/check_compatibility.py"))["CHECKS"]
	tracks = {"pms": "PMS", "interop": "Interoperability", "recovery": "Recovery"}
	manifest = []
	rows = []
	files = {}
	options = ""
	for track, packages in checks.items():
		start = len(rows)
		for package, cases in packages.items():
			if package not in files:
				files[package] = {}
				for source in sorted((ROOT / package).glob("*_test.go")):
					for test in re.finditer(r"^func (Test\w+)\(", source.read_text(), re.M):
						files[package][test[1]] = source.relative_to(ROOT).as_posix()
			for case in cases:
				match = re.search(r"/(?:EAPI-)?([789])(?:/|$)", case)
				eapi = match[1] if match else "Other"
				source = files[package][case.split("/")[0]]
				sections = list(case_references(package, case, eapi)) if track == "pms" else []
				manifest.append({
					"track": track, "package": package, "case": case, "source": source,
					"eapi": eapi if match else None,
					"references": [{"section": number, "url": url} for number, url in sections],
				})
				references = "".join(f' <a href="{url}">§{number}</a>' for number, url in sections)
				rows.append(f'<tr data-track="{track}" data-eapi="{eapi}"><td>{tracks[track]}</td><td>{eapi}</td>'
					f'<td><a href="{REPO}/blob/master/{escape(source)}">{escape(case)}</a>'
					f'<small>{escape(source)}{references}</small></td></tr>')
		options += f'<option value="{track}">{tracks[track]} ({len(rows) - start})</option>'
	for file in REVIEW_FILES:
		shutil.copyfile(ROOT / "docs/compatibility" / file, OUT / file)
	with (OUT / "pms-passages.tsv").open(encoding="utf-8", newline="") as stream:
		passages = list(csv.DictReader(stream, delimiter="\t"))
	reviewed = sum(row["Scope"] != "Open" for row in passages)
	(OUT / "test-matrix.json").write_text(json.dumps({"schema": 1, "cases": manifest}, indent=2) + "\n")
	return f"""
<h2 id="test-matrix">Test matrix</h2>
<p><a href="pms-results.html">See the recorded results</a> or download the
<a download href="pms-run.jsonl">Go events</a>, <a download href="pms-guest.txt">guest checks</a>,
<a download href="pms-userpriv.txt">privilege transcript</a>, and
<a download href="pms-environments.txt">split and merged /usr checks</a>.
Replay the <a download href="pms-profile-inputs.jsonl">76 profile inputs</a> or the
<a download href="pms-metadata.jsonl">nine ebuild metadata inputs</a> with Gentooling.
Download the <a download href="pms-metadata-results.json">Portage and pkgcore field values</a>.</p>
<p>Compare <a download href="pms-use-deps.jsonl">378 USE dependency cases</a> with the
<a download href="pms-use-dep-results.json">library and pretend results</a> or
<a href="differences.html#use-dependencies">read the differences</a>.</p>
<p>Download the <a download href="pms-phase-order.jsonl">source phase fixtures</a>
and <a download href="pms-test-targets.json">recursive make comparison</a>.</p>
<p>Compare <a download href="pms-command-status.jsonl">command exit status fixtures</a>
with the <a download href="pms-command-results.json">staged traces</a>.</p>
<p>Compare <a download href="pms-saved-profiles.jsonl">profile change fixtures</a>
with the <a download href="pms-saved-profile-results.json">staged group observations</a>.</p>
<p>Browse {len(rows)} required cases from the three compatibility suites.
These are the tests each suite must run. For reviewed coverage and open work,
see <a href="pms.html">PMS conformance</a>. Other includes shared checks
and cases without an EAPI in their name.</p>
<p><a download href="test-matrix.json">Download the test matrix (JSON)</a>.
The file lists required cases and references. Run the suites above to collect results.</p>
<p>Download the <a download href="pms-prior.tsv">prior inventory</a>,
<a download href="pms-review.tsv">follow-ups</a>,
<a download href="pms-structures.tsv">numbered material</a>,
<a download href="pms-cells.tsv">table values</a>,
<a download href="pms-assertions.tsv">exact tests for each value</a>,
<a download href="pms-conditions.tsv">conditional wording</a>,
<a download href="pms-footnotes.tsv">footnotes</a>,
<a download href="pms-prose.tsv">guarantees and errors</a>,
<a download href="pms-steps.tsv">algorithm steps and variable descriptions</a>,
<a download href="pms-passages.tsv">prose review by chapter</a>,
<a download href="library-destinations.tsv">library helper comparison</a>, and
<a download href="interactive-plans.tsv">interactive package plans</a> as TSV.
See the <a href="pms-review.html">conformance review</a> for scope and remaining checks.</p>
<p>Download the <a download href="pms-variables.jsonl">phase variable expectations (JSON Lines)</a>
or see <a href="phase-environment.html">how to check shell and child process values</a>.</p>
<p>Each PMS case labeled 7, 8, or 9 links to its edition of the specification.
Select an EAPI and search for <code>13.3.3</code> to check configuration
protection, or <code>11.1.3</code> for Prefix paths.</p>
<p>For chapters 2–14 we count the lowest-level sections that have at least
one linked case in each edition. {section_summary(manifest)}. A single case can cover just one rule
in a section.</p>
<p>The <a href="pms-review.html#review-prose-by-chapter">chapter review</a>
covers {reviewed:,} of {len(passages):,} recorded passages. See the
<a href="pms.html#release-criteria">release criteria</a> for how to assess a candidate.</p>
<div id="case-filter" class="matrix-filter" hidden>
<label>Suite<select id="case-track"><option value="">All suites</option>{options}</select></label>
<label>EAPI<select id="case-eapi"><option value="">All</option>
<option>7</option><option>8</option><option>9</option><option>Other</option></select></label>
<label>Section, test, or source file<input type="search" id="case-query" placeholder="Try RequiredUse"></label>
<output id="case-count" aria-live="polite"></output>
</div>
<div class="table" id="case-list" tabindex="0" role="region" aria-label="Compatibility test cases">
<table><thead><tr><th scope="col">Suite</th><th scope="col">EAPI</th><th scope="col">Test source</th></tr></thead>
<tbody>{''.join(rows)}</tbody></table></div>"""


def article(name, source):
	text = (ROOT / source).read_text()
	if name == "install":
		text = "# Install Arise\n" + section("# Arise", "## Correctness and performance")
		text = re.sub(r"\n\[Project site\].*?\n\n", "\n", text, flags=re.S)
	elif name == "releases":
		earlier = [key[8:] for key in ARTICLES if key.startswith("release-") and f"({key[8:]}.md)" not in text]
		if earlier:
			text += "\n## Earlier releases\n\n" + "\n".join(
				f"- [{v}]({v}.md)" for v in sorted(earlier, key=lambda v: list(map(int, v.split("."))), reverse=True))
	body = render(source, text, name in {"stuck-updates", "rescue", "compatibility", "benchmarks", "tools", "json"})
	if name == "dashboard":
		marker = '<h2 id="review-pending-changes">'
		if marker not in body:
			raise ValueError("Missing dashboard review section")
		body = body.replace(marker, walkthroughs() + marker, 1)
	if name == "benchmarks":
		marker = '<h2 id="real-time-comparisons">Real-time comparisons</h2>'
		if marker not in body:
			raise ValueError("Missing benchmark replay section")
		body = body.replace(marker, marker + replays(), 1)
	if name == "differences":
		before, after = body.split("<h2 ", 1)
		body = before + difference_matrix(REPO, OUT) + "<h2 " + after
		marker = '<h2 id="repository-versions">'
		body = body.replace(marker, header_matrix(OUT) + marker, 1)
		cwd = ROOT / "docs/compatibility/working-directories.json"
		(OUT / cwd.name).write_bytes(cwd.read_bytes())
		marker = '<h2 id="phase-environments">'
		body = body.replace(marker, '<p><a href="working-directories.json" download>Download the 39 directory results (JSON)</a></p>' + marker, 1)
		phase = ROOT / "docs/compatibility/phase-environment.json"
		(OUT / phase.name).write_bytes(phase.read_bytes())
		variables = phase.with_name("phase-variables.json")
		(OUT / variables.name).write_bytes(variables.read_bytes())
		marker = '<h3 id="variable-visibility">'
		body = body.replace(marker, '<p><a href="phase-environment.json" download>Download the 24 environment results (JSON)</a></p>' + marker, 1)
		for filename in ("manager-handoff.json", "pkgcore-handoff.json"):
			(OUT / filename).write_bytes(phase.with_name(filename).read_bytes())
		policy = ROOT / "docs/compatibility/profile-policy.json"
		(OUT / policy.name).write_bytes(policy.read_bytes())
		marker = '<h2 id="profile-substitutions">'
		body = body.replace(marker, '<p><a href="profile-policy.json" download>Download all 67 profile policy results (JSON)</a></p>' + marker, 1)
		marker = '<h2 id="reproduce-a-result">'
		body = body.replace(marker, profile_matrix(OUT) + marker, 1)
	if name == "evidence":
		body = body.replace("</h1>", '</h1><a href="#test-matrix">Browse the test matrix</a>', 1)
		body += case_matrix()
	if name.startswith("release-"):
		body = '<a href="releases.html">← All releases</a>' + body
	if name == "release-" + VERSION:
		body += f'<p><a href="{REPO}/releases/tag/v{VERSION}">Download Arise {VERSION} on GitHub ↗</a></p>'
	side = ""
	if name in GUIDES:
		items = links({k: v[0] for k, v in GUIDES.items()}, name)
		side = ('<details class="guides" open><summary>Documentation</summary>'
			f'<nav aria-label="Documentation">{items}</nav></details>')
	return f'<div class="wrap docs">{side}<article>{body}<a class="source" href="{REPO}/blob/master/{source}">View source on GitHub ↗</a></article></div>'


def build():
	if OUT.exists():
		shutil.rmtree(OUT)
	shutil.copytree(SITE / "assets", OUT / "assets")
	for sample in SAMPLES:
		shutil.copyfile(ROOT / sample, OUT / ROUTES[sample])
	template = Template((SITE / "layout.html").read_text())
	pages = {
		"index": ("Arise — Package management for Gentoo Linux", home()),
		"commands": ("Command reference", commands()),
	}
	for name, (title, source) in ARTICLES.items():
		pages[name] = title, article(name, source)
	for name, (title, content) in pages.items():
		nav = name
		if name in {"rescue", "stuck-updates"}:
			nav = "rescue"
		elif name in GUIDES:
			nav = "docs"
		elif name.startswith("release-"):
			nav = "releases"
		description = "Arise is an experimental Gentoo package manager for fast searches, reviewed repairs, and system rescue even when Python or emerge cannot start."
		page = template.substitute(title=escape(title if name == "index" else title + " · Arise"),
			description=description if name == "index" else escape(title) + " · Arise documentation for Gentoo Linux.",
			navigation=links(NAV, nav), repo=REPO, content=content)
		(OUT / (name + ".html")).write_text(page)
	# Old URLs point to the historical text, including for users without JS.
	for patch in range(5, 68):
		version = f"0.0.{patch}"
		url = f"{REPO}/blob/{HISTORY}/docs/releases/{version}.md"
		(OUT / f"release-{version}.html").write_text(
			f'<!doctype html><html lang="en"><meta charset="utf-8"><meta name="robots" content="noindex">'
			f'<title>Arise {version}</title><meta http-equiv="refresh" content="0; url={url}">'
			f'<h1>Arise {version}</h1><a href="{url}">Archived notes</a> · '
			'<a href="releases.html">Current release</a></html>')
	print(f"Built {len(pages)} pages in {OUT}")


if __name__ == "__main__":
	build()
