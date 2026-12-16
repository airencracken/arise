from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from compare_installed_state import collect


class InstalledStateComparison(unittest.TestCase):
	def test_staging_requires_the_expected_payload(self):
		fixture = {"eapi": "9", "app-misc/probe/probe-1.ebuild": "EAPI=9", "eclass/savedstate.eclass": ""}
		for status, payload in ((0, None), (0, b"2\n"), (1, b"1\n")):
			with self.subTest(status=status, payload=payload), tempfile.TemporaryDirectory() as directory:
				def stage(root, *args, **kwargs):
					if payload is not None:
						path = root / "tmp/portage/app-misc/probe-1/image/usr/share/payload"
						path.parent.mkdir(parents=True)
						path.write_bytes(payload)
					return status, "test diagnostic"

				with patch("compare_installed_state.probe", stage):
					with self.assertRaisesRegex(ValueError, "test diagnostic"):
						collect(Path(directory), fixture, "pebuild", False)
				self.assertEqual(list(Path(directory).iterdir()), [])
