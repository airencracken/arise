from pathlib import Path
import json
import tempfile
import subprocess
import unittest
from unittest.mock import patch

import manager_handoff as lab


class ManagerHandoff(unittest.TestCase):
	def test_refuses_host_before_writing(self):
		with patch.object(lab.os, "geteuid", return_value=0), \
				patch.object(Path, "read_text", return_value="disk / ext4 rw 0 0\n"), \
				patch.object(lab, "write") as write:
			with self.assertRaisesRegex(RuntimeError, "tmpfs"):
				lab.prepare()
			write.assert_not_called()

	def test_hook_order_and_identity(self):
		trace = ["pkg_prerm app-test/moved-handoff-1 app-misc/handoff-1 []",
			"pkg_postrm app-test/moved-handoff-1 app-misc/handoff-1 []"]
		with tempfile.TemporaryDirectory() as tmp, patch.object(lab, "TRACE", Path(tmp)/"trace"):
			for actual in (trace[:1], trace + trace, trace[::-1], [trace[0].replace("[]", "[unset]"), trace[1]],
					[line.replace("app-test/moved-handoff", "app-misc/handoff") for line in trace]):
				with self.subTest(actual=actual), self.assertRaisesRegex(RuntimeError, "saved hooks"):
					lab.TRACE.write_text("\n".join(actual))
					lab.check_trace(trace)

	def test_broken_records_and_config(self):
		with tempfile.TemporaryDirectory() as tmp:
			root = Path(tmp)
			db = root/"db"
			db.mkdir()
			config = root/"handoff.conf"
			config.write_text("local\n")
			pending = root/"._cfg0000_handoff.conf"
			pending.write_text("2\n")
			payload = root/"payload"
			payload.mkdir()
			(payload/"current").symlink_to("payload")
			for name in ("payload", "only-2"):
				(payload/name).write_text("2\n")
			contents = "sym /opt/handoff/current -> payload 1\n"
			for path in (config, payload/"payload", payload/"only-2"):
				contents += f"obj {path} 26ab0db90d72e28ad0ba1e22ee510510 1\n"
			with patch.multiple(lab, CONFIG=config, PAYLOAD=payload), \
					patch.object(lab, "owner", return_value=(0, 0, False)):
				(db/"CONTENTS").write_text(contents)
				lab.verify_files(db, "2", "emerge", str(pending))
				(db/"CONTENTS").write_text(contents.replace("26ab", "ffff", 1))
				with self.assertRaisesRegex(RuntimeError, "digests"):
					lab.verify_files(db, "2", "emerge", str(pending))
				config.write_text("2\n")
				with self.assertRaisesRegex(RuntimeError, "protected config"):
					lab.verify_files(db, "2", "emerge", str(pending))

	def test_incomplete_or_duplicate_guest_rows(self):
		source = Path(__file__).resolve().parents[1]/"docs/compatibility/manager-handoff.json"
		rows = json.loads(source.read_text())
		lines = ["HANDOFF " + json.dumps(row) for row in rows]
		self.assertEqual(lab.collect(["boot"] + lines[::-1]), rows)
		for invalid in (lines[:-1], lines[:-1]+lines[:1]):
			with self.assertRaisesRegex(RuntimeError, "coverage"):
				lab.collect(invalid)

	def test_pkgcore_status_and_diagnostics(self):
		statuses = []
		for rc, out, err in ((1, "configuring...", ""), (0, "configuring...", ""),
				(1, "no matches", ""), (1, "configuring...", "readonly variable"), (2, "configuring...", "")):
			with self.subTest(rc=rc, out=out, err=err), patch.object(lab.subprocess, "run",
					return_value=subprocess.CompletedProcess([], rc, out, err)):
				if rc in (0, 1) and out == "configuring..." and not err:
					lab.configure("pmerge", lab.CP, statuses)
				else:
					with self.assertRaises(RuntimeError):
						lab.configure("pmerge", lab.CP, statuses)
		self.assertEqual(statuses, [1, 0])

	def test_pkgcore_reports_both_orders(self):
		source = Path(__file__).resolve().parents[1]/"docs/compatibility/pkgcore-handoff.json"
		rows = json.loads(source.read_text())
		lines = ["HANDOFF " + json.dumps(row) for row in rows]
		self.assertEqual(lab.collect(lines, "pmerge"), rows)
		with self.assertRaisesRegex(RuntimeError, "coverage"):
			lab.collect(lines)
		rows[0]["pconfig_status"].pop()
		with self.assertRaisesRegex(RuntimeError, "pconfig count"):
			lab.collect(["HANDOFF " + json.dumps(row) for row in rows], "pmerge")
