import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import rescue_lab as lab


class RescueLabTest(unittest.TestCase):
	def setUp(self):
		tmp = tempfile.TemporaryDirectory()
		self.addCleanup(tmp.cleanup)
		self.base = Path(tmp.name)
		self.source = self.base / "source with spaces"
		self.output = self.base / "private labs"
		self.output.mkdir()
		self.package = lab.VDB / "app-misc/example-1"
		self.record = self.source / self.package
		self.record.mkdir(parents=True)
		(self.record / "SLOT").write_bytes(b"0/7\n")
		(self.record / "RDEPEND").write_bytes(b"dev-libs/missing\n")
		(self.record / "CONTENTS").write_bytes(b"dir /usr/bin\n")
		(self.source / lab.WORLD).mkdir(parents=True)
		(self.source / lab.WORLD / "world").write_bytes(b"app-misc/example\n")

	@staticmethod
	def cli(cmd, **kwargs):
		root = Path(kwargs["env"]["ROOT"])
		if cmd != ["arise", "--json", "--vdb-dir", root / lab.VDB, "doctor", cmd[-1]]:
			raise AssertionError(cmd)
		data = {"schema": 1, "records_read": 1, "findings": []}
		if cmd[-1] == "deps":
			data["findings"].append({"package": "app-misc/example-1", "requirement": "dev-libs/missing"})
		return subprocess.CompletedProcess(cmd, int(bool(data["findings"])), json.dumps(data).encode())

	@patch("rescue_lab.subprocess.run", side_effect=cli)
	def test_independent_replay_and_metadata_allowlist(self, run):
		for name in ("environment.bz2", ".environment", "example-1.ebuild", "private"):
			(self.record / name).write_text("secret")
		(self.source / lab.WORLD / "world_sets").touch()
		capture, baseline = lab.capture("arise", self.source, self.output)
		self.assertEqual(capture.stat().st_mode & 0o077, 0)
		root = capture / "root"
		self.assertEqual({p.name for p in (root / self.package).iterdir()}, {"SLOT", "CONTENTS", "RDEPEND"})
		self.assertEqual((root / lab.WORLD / "world").read_bytes(), b"app-misc/example\n")
		self.assertEqual((root / lab.WORLD / "world_sets").read_bytes(), b"")
		(self.record / "SLOT").write_text("0/8")
		self.source.rename(self.base / "offline")
		self.assertEqual(lab.replay("arise", capture), baseline)
		self.assertEqual((root / self.package / "SLOT").read_bytes(), b"0/7\n")
		(root / self.package / "USE").write_text("new")
		with self.assertRaisesRegex(ValueError, "changed"):
			lab.replay("arise", capture)
		self.assertEqual(run.call_count, 6)

	def test_symlink_and_fifo_are_not_followed(self):
		outside = self.base / "private"
		outside.write_text("private")
		link = self.record / "USE"
		link.symlink_to(outside)
		with self.assertRaises((ValueError, OSError)):
			lab.capture("arise", self.source, self.output)
		link.unlink()
		os.mkfifo(link)
		with self.assertRaises(ValueError):
			lab.capture("arise", self.source, self.output)
		self.assertEqual(list(self.output.iterdir()), [])

	def test_linked_category_and_nested_destination(self):
		(self.source / lab.VDB / "linked").symlink_to(self.record.parent)
		with self.assertRaisesRegex(ValueError, "linked"):
			lab.capture("arise", self.source, self.output)
		with self.assertRaisesRegex(ValueError, "outside"):
			lab.capture("arise", self.source, self.record)
		self.assertEqual(list(self.output.iterdir()), [])

	def test_source_changes_abort_even_if_diagnosis_does_not(self):
		def change(*args, **kwargs):
			(self.source / lab.WORLD / "world").write_text("app-misc/another\n")
			return self.cli(*args, **kwargs)
		with patch("rescue_lab.subprocess.run", side_effect=change):
			with self.assertRaisesRegex(ValueError, "changed during capture"):
				lab.capture("arise", self.source, self.output)
		self.assertEqual(list(self.output.iterdir()), [])

	def test_same_count_different_finding_is_not_a_match(self):
		def changed(cmd, **kwargs):
			result = self.cli(cmd, **kwargs)
			if kwargs["env"]["ROOT"] != str(self.source):
				result.stdout = result.stdout.replace(b"dev-libs/missing", b"dev-libs/other")
			return result
		with patch("rescue_lab.subprocess.run", side_effect=changed):
			with self.assertRaisesRegex(ValueError, "differ"):
				lab.capture("arise", self.source, self.output)
		self.assertEqual(list(self.output.iterdir()), [])

	def test_rejects_partial_scan(self):
		def partial(cmd, **kwargs):
			result = self.cli(cmd, **kwargs)
			result.stdout = result.stdout.replace(b'"records_read": 1', b'"records_read": 2')
			return result
		with patch("rescue_lab.subprocess.run", side_effect=partial):
			with self.assertRaisesRegex(ValueError, "record count"):
				lab.capture("arise", self.source, self.output)
		self.assertEqual(list(self.output.iterdir()), [])

	def test_diagnostic_errors_cannot_masquerade_as_findings(self):
		for code, text in [(1, b""), (1, b"{}"), (1, b'{"schema":1,"findings":[],"records_read":1}'), (2, b"")]:
			with self.subTest(code=code, text=text), patch("rescue_lab.subprocess.run",
					return_value=subprocess.CompletedProcess([], code, text)):
				with self.assertRaises(ValueError):
					lab.capture("arise", self.source, self.output)
				self.assertEqual(list(self.output.iterdir()), [])
