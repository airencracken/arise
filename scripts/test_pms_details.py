import csv
import unittest

import pms_audit as audit
from pms_details import BRANCH, CELL, Details, verify_inventory, verify_source


HTML = """<a id="x1-120002.1"></a>Unless explicitly specified otherwise,
<span class="id">Table&nbsp;2.1:</span>
<table>
<tr><td>EAPI</td><td>Banned?</td></tr>
<tr><td></td><td>one</td><td>two</td></tr>
<tr><td>7, 8</td><td>No</td><td>No</td></tr>
<tr><td>9</td><td>Yes</td><td>No</td></tr>
<tr><td>EAPI</td><td>three</td><td></td></tr>
<tr><td>9</td><td>Yes</td><td></td></tr>
</table>
<table><caption><span class="id">Table 2.2:</span></caption>
<tr><td>Variable</td><td>Legal in</td><td>Consistent?</td><td>Description</td></tr>
<tr><td>T</td><td>All</td><td>Partially<sup>6</sup></td><td>A path</td></tr></table>
<h2 class="appendixHead">Except here</h2>"""


class DetailTest(unittest.TestCase):
	def test_panels_scope_footnotes_and_exceptions(self):
		scan = Details("9")
		scan.feed(HTML)
		self.assertEqual(list(scan.cells()), [
			("9", "2.1", "EAPI", "one", "Yes"), ("9", "2.1", "EAPI", "two", "No"),
			("9", "2.1", "EAPI", "three", "Yes"), ("9", "2.2", "T", "Legal in", "All"),
			("9", "2.2", "T", "Consistent?", "Partially6")])
		self.assertEqual(scan.branches, [("9", "2.1", "1", "1", "unless"), ("9", "2.1", "1", "2", "otherwise")])
		cells = [dict(zip(CELL, row)) for row in scan.cells()]
		conditions = [dict(zip(BRANCH, row)) for row in scan.branches]
		verify_source("9", HTML, cells, conditions)
		for before, after in (("7, 8", "7, 8, 9"), ("otherwise", "instead"),
				("Yes", "No"), ("three", "four"), ("<td>9", "<td>8"), ("<sup>6", "<sup>5")):
			with self.subTest(before=before), self.assertRaises(ValueError):
				verify_source("9", HTML.replace(before, after, 1), cells, conditions)

	def test_evidence_and_edition(self):
		def rows(name):
			with audit.QUEUE.with_name(name).open(encoding="utf-8", newline="") as f:
				return list(csv.DictReader(f, delimiter="\t"))
		cells = rows("pms-cells.tsv")
		branches = rows("pms-conditions.tsv")
		headings, _ = audit.structures(rows("pms-structures.tsv"))
		families = audit.case_families()
		self.assertTrue(verify_inventory(cells, branches, headings, families))
		for invalid in (cells + cells[:1], cells[1:], [cells[0] | {"Evidence": "unknown"}] + cells[1:]):
			with self.assertRaises(ValueError):
				verify_inventory(invalid, branches, headings, families)
		del families["7", "TableCapabilities"]
		with self.assertRaisesRegex(ValueError, "no evidence"):
			verify_inventory(cells, branches, headings, families)


class AssertionTest(unittest.TestCase):
	def test_bind_exact_case(self):
		cell = dict(EAPI="9", Table="12.7", Row="EAPI", Column="Supports pipestatus?", Value="Yes")
		proof = dict(cell, Kind="observed", Package="internal/phaseproto", Test="TestPMSPipeline/9/last")
		check = audit.pms_details.assertion_index
		index = check([cell], [proof], audit.PACKAGES)
		self.assertEqual(next(iter(index.values())), (("internal/phaseproto", proof["Test"]), "Yes", "observed"))
		for rows in ([], [proof, proof], [proof | {"Kind": "unknown"}], [proof | {"Column": "Other"}],
				[proof | {"Package": "other"}], [proof | {"Test": "TestPMSPipeline/7/assert"}]):
			with self.subTest(rows=rows), self.assertRaises(ValueError):
				check([cell], rows, audit.PACKAGES)


class ReviewTest(unittest.TestCase):
	def test_footnotes_match_citations(self):
		note = {"EAPI": "9", "Anchor": "fn1x12"}
		cite = '<a href="#fn1x12">1</a>'
		target = "<a href='#fn1x12-bk' id='fn1x12'>text</a>"
		check = audit.pms_details.verify_notes
		check("9", cite + cite + target, [note])
		for source in (cite, target, cite + target + target, cite.replace("fn1", "fn2") + target):
			with self.subTest(source=source), self.assertRaises(ValueError):
				check("9", source, [note])
		with self.assertRaises(ValueError):
			check("9", cite + target, [note, note])

	def test_prose_locations(self):
		source = """<a id='x1-120002.1'></a>Always guaranteed.
This is
an error.<table><tr><td>never</td></tr></table><h2 class='appendixHead'>never</h2>"""
		rows = [dict(zip(BRANCH, ("9", "2.1", line, offset, phrase))) for line, offset, phrase in (
			("1", "1", "always"), ("1", "2", "guaranteed"), ("2", "1", "is an error"))]
		verify_source("9", source, [], [], rows)
		with self.assertRaises(ValueError):
			verify_source("9", source.replace("Always", "Usually"), [], [], rows)

	def test_phase_access_matches_section_and_edition(self):
		row = dict(EAPI="8", Section="9.1.10", Scope="PhaseAccess",
			Cases="TestPMSGuestPhaseAccess/8/pkg_preinst", Review="Read root and image files")
		self.assertEqual(audit.pms_details.review_cases([row], {}), set())
		for bad in (dict(Section="9.1.11"), dict(Section="8.1"), dict(EAPI="7"), dict(Cases="-")):
			with self.subTest(bad=bad), self.assertRaisesRegex(ValueError, "invalid phase access"):
				audit.pms_details.review_cases([row | bad], {})

	def test_userpriv_needs_both_guest_controls(self):
		for api in "789":
			ordinary, restricted = (f"TestPMSGuestUserpriv/{api}/{mode}" for mode in ("ordinary", "restricted"))
			row = dict(EAPI=api, Section="8.2.8" if api == "7" else "7.3.6", Scope="Userpriv", Cases=ordinary+" "+restricted,
				Review="Compare real and effective credentials")
			self.assertEqual(audit.pms_details.review_cases([row], {}), set())
			for bad in (dict(Cases=ordinary), dict(Cases=restricted), dict(Cases=ordinary+" "+ordinary),
					dict(EAPI="8" if api=="9" else "9"), dict(Section="7.3.6" if api == "7" else "8.2.8")):
				with self.subTest(bad=bad), self.assertRaisesRegex(ValueError, "invalid userpriv"):
					audit.pms_details.review_cases([row | bad], {})

	def test_merge_guest_bindings(self):
		for api in "789":
			for scope, probe in (("Labels", "Labels"), ("Guest", "Ownership")):
				row = dict(EAPI=api, Section="13.2.1", Scope=scope, Cases=f"TestPMSGuest{probe}/{api}", Review="Directory")
				review = audit.pms_details.review_cases
				self.assertEqual(review([row], {}), set())
				self.assertEqual(review([row | dict(Section="13.3.1")], {}), set())
				for changed in (dict(Section="13.3.3"), dict(EAPI="8" if api=="7" else "7"),
						dict(Scope="Guest" if scope=="Labels" else "Labels"), dict(Cases="-")):
					with self.assertRaises(ValueError):
						review([row | changed], {})

	def test_exact_cases_and_exclusions(self):
		review = audit.pms_details.review_cases
		fingerprint = audit.pms_details.review_fingerprint
		case = "TestPMSQueryDomains/8"
		row = dict(EAPI="8", Section="12.3.4", Scope="Manager", Cases=case, Review="Match selected root")
		guest = dict(row, Section="13.3.1", Scope="Guest", Cases="TestPMSGuestOwnership/8")
		author = dict(row, Scope="Author", Cases="-")
		self.assertEqual(review([row, guest, author], audit.PACKAGES), {("internal/phaseproto", case)})
		for invalid in (dict(row, Cases=case+" "+case), dict(row, Cases="TestPMSQueryDomains/7"),
				dict(row, Cases="TestPMSQueryDomains"), dict(row, Cases=""), dict(row, Review=" "),
				dict(guest, Cases=case), dict(author, Cases=case), dict(row, Scope="unknown")):
			with self.subTest(invalid=invalid), self.assertRaises(ValueError):
				review([invalid], audit.PACKAGES)
		self.assertEqual(fingerprint([row, author]), fingerprint([author, row]))
		for field, value in (("Section", "12.3.5"), ("Scope", "Guest"), ("Cases", "TestPMSVersionHelpers/8")):
			self.assertNotEqual(fingerprint([row]), fingerprint([row | {field: value}]))


class StepTest(unittest.TestCase):
	def test_each_instruction_and_description_once(self):
		details = Details("9")
		details.feed(HTML)
		header = """Algorithm 12.1: <span class='ALCitem'>1:</span><span class="ALCitem">2:</span>"""
		algorithm = dict(EAPI="9", Kind="Algorithm", Item="12.1", Steps="1-2")
		note = dict(EAPI="9", Kind="Description", Item="2.2", Steps="T")
		verify = audit.pms_details.verify_steps
		self.assertEqual(verify(details, header, [algorithm, note]), 3)
		for rows in ([algorithm], [note], [algorithm, note, note], [dict(algorithm, Steps="2-1"), note],
				[dict(algorithm, Steps="1-1"), note], [algorithm, dict(note, Steps="HOME")],
				[dict(algorithm, Item="12.2"), note], [dict(algorithm, EAPI="7"), note]):
			with self.subTest(rows=rows), self.assertRaises(ValueError):
				verify(details, header, rows)
		with self.assertRaises(ValueError):
			verify(details, header.replace("2:", "1:"), [algorithm, note])
