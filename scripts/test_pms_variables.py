import json
import unittest

from pms_review import QUEUE
import pms_variables as variables


class VariableAuditTest(unittest.TestCase):
	def test_table_scopes(self):
		# Include both physical rows for D, a footnote and a repeated scope.
		rows = [("D", "src_*"), ("D (continued)", "pkg_preinst"),
			("SYSROOT", "src_*, pkg_setup4"), ("ESYSROOT", "Ditto"),
			("REPLACING_VERSIONS", "pkg_* (see text)")]
		rows.extend((name, "All") for name in variables.REMOVED)
		rows.extend((f"VAR_{chr(65 + n)}", "All") for n in range(25))
		html = "Defined variables</span>" + "".join(
			f"<tr><td>{name}</td><td>{scope}</td><td></td><td></td></tr>" for name, scope in rows) + "</table>"
		legal = variables.scopes(html)
		self.assertEqual(legal["REPLACING_VERSIONS"], {"pkg_preinst", "pkg_postinst"})
		self.assertIn("pkg_setup", legal["ESYSROOT"])
		self.assertEqual(legal["ESYSROOT"], legal["SYSROOT"])
		self.assertIn("src_unpack", legal["D"])
		self.assertIn("pkg_preinst", legal["D"])
		with self.assertRaises(ValueError):
			variables.scopes(html.replace("pkg_setup4", "pkg_unknown"))

	def test_download_contract(self):
		with QUEUE.with_name("pms-variables.jsonl").open() as stream:
			rows = list(map(json.loads, stream))
		self.assertEqual(len(rows), 48)
		for api, total in zip("789", (313, 316, 326)):
			observed = [row for row in rows if row["eapi"] == api]
			legal = {}
			for row in observed:
				for name in row["exported"] + row.get("shell_only", []):
					legal.setdefault(name, set()).add(row["phase"])
			self.assertEqual(variables.verify(api, legal, observed), total)
			first, *rest = observed
			for bad in (rest, observed + [first], [dict(first, exported=[]), *rest],
					[dict(first, optional=["REPLACING_VERSIONS"]), *rest],
					[dict(first, inaccessible=[]), *rest]):
				with self.assertRaises(ValueError):
					variables.verify(api, legal, bad)


class VisibilityComparisonTest(unittest.TestCase):
	def test_markers(self):
		from compare_phase_variables import observation
		checks = {("src_unpack", "A"): "exported", ("src_unpack", "D"): "shell_only"}
		log = "PMS_VIS src_unpack A exported\nPMS_VIS src_unpack D shell_only\n"
		self.assertEqual(observation(0, log, checks), [])
		self.assertEqual(observation(0, log.replace("A exported", "A absent"), checks),
			[dict(phase="src_unpack", name="A", expected="exported", observed="absent")])
		for code, text in [(1, log), (0, ""), (0, log + log), (0, log.replace("D ", "X ")),
				(0, log.replace("shell_only", "unknown")), (0, "\n".join(reversed(log.splitlines())))]:
			with self.assertRaises(ValueError):
				observation(code, text, checks)

	def test_fixture_rejects_invalid_names(self):
		from compare_phase_variables import fixture
		for key in ("", "A; echo invalid", "A A", "$A", "A"):
			with self.assertRaisesRegex(ValueError, "invalid name"):
				fixture("9", [dict(eapi="9", phase="pkg_setup", exported=["A", key])])
