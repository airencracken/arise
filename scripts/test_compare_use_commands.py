import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

from compare_use_commands import decision, fixture


class UseCommandsTest(unittest.TestCase):
	def test_only_explicit_answers_count(self):
		plan = "cat/probe-1::gentoo\nTotal: 1 package"
		self.assertTrue(decision(0, plan))
		self.assertFalse(decision(1, plan + "\nfailed REQUIRED_USE"))
		self.assertFalse(decision(1, "cat/probe-1 REQUIRED_USE flag constraints are unsatisfied"))
		for code, text in [(1, plan), (0, "no package"), (1, "cat/probe-1 malformed REQUIRED_USE")]:
			with self.assertRaises(ValueError):
				decision(code, text)

	def test_fixture_rejects_non_corpus_inputs(self):
		with TemporaryDirectory() as directory:
			root = Path(directory)
			for args in [("9\n", "a", ""), ("7", "$(echo a)", ""), ("8", "a", 'a"')]:
				with self.assertRaises(ValueError):
					fixture(root, *args)
			self.assertFalse(list(root.iterdir()))
