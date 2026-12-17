import unittest

from compare_saved_profiles import declaration, inspect_image


class ProfileComparison(unittest.TestCase):
	def test_requires_build_variable_and_exact_marker(self):
		for value in ("shell", "exported"):
			self.assertEqual(inspect_image(f"install build {value} original\n"), value)
		self.assertEqual(inspect_image("install missing shell original\n"), "missing")
		for text in ("", "install current shell original\n", "install missing exported original\n",
				"install build shell unset\n", "install build shell original\n" * 2):
			with self.assertRaises(ValueError):
				inspect_image(text)

	def test_requires_a_saved_control_and_ignores_body_references(self):
		control = 'declare -x PROBE_ORDINARY="original"\n'
		self.assertFalse(declaration(control + '    echo "$USE_EXPAND"\nUSE_EXPAND_VALUES_CPU=a\n'))
		for prefix in ("", "declare -- ", "declare -x ", "export "):
			self.assertTrue(declaration(control + prefix + 'USE_EXPAND="PROFILE_PROBE"\n'))
		for text in ("", control * 2, control + "USE_EXPAND=x\nUSE_EXPAND=y\n"):
			with self.assertRaises(ValueError):
				declaration(text)
