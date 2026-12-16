import unittest
from compare_blockers import decision


class BlockerDecisions(unittest.TestCase):
	def test_plan_actions(self):
		app = "[ebuild N ] cat/app-1:0::gentoo\n"
		self.assertEqual(decision("arise", 0, app), "keep")
		self.assertEqual(decision("arise", 0, "[ebuild U ] cat/lib-2:0::gentoo\n" + app), "upgrade")
		self.assertEqual(decision("portage", 0, app + "[uninstall ] cat/lib-1 to /tmp/example/\n"), "remove")
		for output in ("", "[ebuild U ] cat/lib-2", app + "[ebuild NS ] cat/lib-3:1", app + app):
			with self.subTest(output=output), self.assertRaises(ValueError):
				decision("arise", 0, output)

	def test_rejection_needs_blocker_diagnostic(self):
		for tool, text in (("arise", "cat/app remains blocked by cat/app"),
				("portage", "[blocks B ] cat/app"),
				("pkgcore", "failed due to rdepend blocker: !!<cat/lib-2"),
				("pkgcore", "failed due to failed inserting: [<atom !cat/app @#1>]")):
			self.assertEqual(decision(tool, 1, text), "reject")
			for status, output in ((1, "bad profile"), (2, text), (0, text)):
				with self.subTest(tool=tool, code=status), self.assertRaises(ValueError):
					decision(tool, status, output)
