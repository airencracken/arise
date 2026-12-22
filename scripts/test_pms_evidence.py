import json
import unittest

from pms_audit import QUEUE, userpriv_results
from pms_evidence import select


class EvidenceTest(unittest.TestCase):
	def test_requires_exactly_one_case_and_package_pass(self):
		required = {("pkg", "TestExample")}
		case = dict(Package="pkg", Test="TestExample", Action="pass")
		package = dict(Package="pkg", Action="pass")
		noise = dict(case, Action="output", Output="unrelated local build data")
		def run(*records):
			return select(map(json.dumps, records), required)
		self.assertEqual(run(case, noise, package), [case, package])
		for bad in ((case,), (package,), (case, case, package), (case, package, package),
				(dict(case, Package="other"), package), (case, dict(case, Action="skip"), package),
				(case, dict(package, Action="fail")), (case, package, dict(package, Package="other", Action="fail"))):
			with self.subTest(bad=bad), self.assertRaises(ValueError):
				run(*bad)

	def test_reports_the_missing_or_repeated_result(self):
		required = {("pkg", "TestExample/7")}
		package = dict(Package="pkg", Action="pass")
		case = dict(package, Test="TestExample/7")
		for events, detail in (
			([package], "pkg TestExample/7 passed 0 times"),
			([package, case, case], "pkg TestExample/7 passed 2 times"),
			([case], "pkg (package) passed 0 times"),
		):
			with self.subTest(events=events), self.assertRaises(ValueError) as failure:
				select(map(json.dumps, events), required)
			self.assertIn(detail, str(failure.exception))

	def test_privilege_transcript_requires_matching_credentials(self):
		text = QUEUE.with_name("pms-userpriv.txt").read_text()
		userpriv_results(text)
		for broken in (text + text, text.replace("/7/ordinary", "/8/ordinary"),
				text.replace("EUID 250", "EUID 0", 1), text.replace("EUID 0", "EUID 250", 1),
				text.replace("/9/pkg_setup", "/9/pkg_config"), text.replace("2 protected", "1 protected", 1),
				text.replace("pkg_prerm UID and EUID 0", "pkg_prerm UID and EUID 250"),
				text.replace("--- PASS:", "--- SKIP:", 1)):
			with self.assertRaises(ValueError):
				userpriv_results(broken)
