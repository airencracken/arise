import unittest

from compare_command_status import observation


class CommandStatusTest(unittest.TestCase):
	def test_status_controls(self):
		control = "37\nentered\n42\nvia xargs\n"
		clean = control + "caught\ncaught\nclean\n"
		self.assertEqual(observation("7", clean), clean)
		for data in (clean.replace("entered\n", ""), clean.replace("via xargs", ""), clean[:-1],
				clean.replace("42", "127"), clean + "extra\n", clean.replace("caught", "error")):
			with self.assertRaises(ValueError):
				observation("8", data)
		with self.assertRaises(ValueError):
			observation("9", clean)
