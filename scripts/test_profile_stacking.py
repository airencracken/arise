import unittest

from compare_profile_stacking import checked_rows


class StackComparison(unittest.TestCase):
	def test_group_only_identical_inputs_and_answers(self):
		cases = [dict(id=i, op="profile-stack", eapi=api, args=["tokens", "USE", "USE=-*"], want="value=")
			for i, api in enumerate("789")]
		results = [dict(id=i, got="value=") for i in range(3)]
		other = [*results[:2], dict(id=2, got="value=-*")]
		rows = checked_rows(cases, results, other)
		self.assertEqual([r["eapis"] for r in rows], [["7", "8"], ["9"]])
		self.assertEqual(rows[1]["arise"], "")
		self.assertEqual(rows[1]["pkgcore"], "-*")
		for broken in (results[:-1], results[::-1], [dict(id=0, got=""), *results[1:]]):
			with self.assertRaises(ValueError):
				checked_rows(cases, broken, results)
		with self.assertRaises(ValueError):
			checked_rows([cases[0], cases[0]], [results[0]] * 2, [results[0]] * 2)
