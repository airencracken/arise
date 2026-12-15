import unittest

from check_compatibility import discrepancies


class EvidenceTest(unittest.TestCase):
	def test_requires_individual_eapi_results(self):
		events = [{"Action": "pass", "Test": name} for name in ["Worker", "Worker/7", "Worker/8"]]
		self.assertEqual(discrepancies(events, ["Worker/7", "Worker/8", "Worker/9"]), ["Worker/9"])

	def test_failed_or_skipped_children_block_passing_parent(self):
		for action in ("fail", "skip"):
			events = [{"Action": "pass", "Test": "Worker"}, {"Action": action, "Test": "Worker/9"}]
			self.assertEqual(discrepancies(events, ["Worker"]), ["Worker/9"])

	def test_complete(self):
		self.assertEqual(discrepancies([{"Action": "pass", "Test": "Worker/9"}], ["Worker/9"]), [])


if __name__ == "__main__":
	unittest.main()
