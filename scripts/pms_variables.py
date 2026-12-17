"""Reconcile the Gentooling source-phase corpus with the frozen §11.1 tables."""
from collections import defaultdict
from html.parser import HTMLParser
import json
import re

PHASES = ("global pkg_pretend pkg_setup pkg_nofetch src_unpack src_prepare src_configure "
	"src_compile src_test src_install pkg_preinst pkg_postinst pkg_prerm pkg_postrm pkg_config pkg_info").split()
REMOVED = {"AA", "KV", "PORTDIR", "ECLASSDIR", "DESTTREE", "INSDESTTREE"}
EXPORTED = {"BROOT", "SYSROOT", "ESYSROOT", "HOME", "TMPDIR"}


class Table(HTMLParser):
	def __init__(self):
		super().__init__()
		self.rows = []
		self.cells = []
		self.active = False

	def handle_starttag(self, tag, attrs):
		if tag == "tr":
			self.cells = []
		elif tag in ("td", "th"):
			self.cells.append("")
			self.active = True

	def handle_data(self, data):
		if self.active:
			self.cells[-1] += data

	def handle_endtag(self, tag):
		if tag in ("td", "th"):
			self.active = False
		elif tag == "tr" and len(self.cells) == 4:
			name, scope = (" ".join(cell.split()) for cell in self.cells[:2])
			if name and name != "Variable":
				self.rows.append((name, scope))


def scopes(html):
	# The TeX renderer changed caption markup in PMS 9.
	start = html.index("id='defined-variables1'" if "id='defined-variables1'" in html else "Defined variables</span>")
	table = Table()
	table.feed(html[start:html.index("</table>", start)])
	legal = defaultdict(set)
	previous = ""
	for name, scope in table.rows:
		name = name.removesuffix(" (continued)").rstrip("0123456789")
		if scope == "Ditto":
			scope = previous
		previous = scope
		if name == "REPLACING_VERSIONS":
			# §11.1.2 narrows the older editions' pkg_* (see text).
			scope = "pkg_preinst, pkg_postinst"
		for token in re.sub(r"\d+", "", scope).split(","):
			token = token.strip()
			if token == "All":
				legal[name].update(PHASES)
			elif token in ("src_*", "pkg_*"):
				legal[name].update(p for p in PHASES if p.startswith(token[:-1]))
			elif token == "global scope" or token in PHASES:
				legal[name].add(token.split()[0])
			else:
				raise ValueError(f"unexpected scope for {name}: {token!r}")
	if len(legal) != 35 or not REMOVED <= legal.keys():
		raise ValueError("unexpected §11.1 variable inventory")
	return legal


def verify(api, legal, rows):
	seen = set()
	count = 0
	for row in rows:
		if row["eapi"] != api:
			continue
		phase = row["phase"]
		if phase not in PHASES or phase in seen:
			raise ValueError(f"unexpected or duplicate PMS {api} phase {phase}")
		seen.add(phase)
		required = {key for key, phases in legal.items() if phase in phases} - REMOVED
		export = required & EXPORTED if api == "9" else required
		want = dict(exported=export, shell_only=required - export,
			optional={"REPLACING_VERSIONS"} if phase in ("pkg_setup", "pkg_pretend") else set(),
			inaccessible={"DESTTREE", "INSDESTTREE"})
		for key, names in want.items():
			values = row.get(key, [])
			if sorted(values) != sorted(names):
				raise ValueError(f"PMS {api} {phase} {key}: got {values}, expected {sorted(names)}")
		count += len(required)
	if seen != set(PHASES):
		raise ValueError(f"missing PMS {api} observations {sorted(set(PHASES) - seen)}")
	return count


def reconcile(api, html, path):
	with path.open(encoding="utf-8") as stream:
		rows = [json.loads(line) for line in stream]
	if len(rows) != 3 * len(PHASES):
		raise ValueError("unexpected number of variable observations")
	return verify(api, scopes(html), rows)
