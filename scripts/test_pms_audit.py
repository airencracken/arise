import contextlib
import csv
import io
import json
import unittest
from unittest.mock import patch

import pms_audit as audit


class AuditTest(unittest.TestCase):
	def setUp(self):
		with audit.PRIOR.open(encoding="utf-8", newline="") as stream:
			self.prior = list(csv.DictReader(stream, delimiter="\t"))
		self.queue = audit.read_queue()

	def test_all_tracks_requires_userpriv_evidence(self):
		error = io.StringIO()
		with patch("sys.argv", ["pms_audit", "--all-tracks", "--events", "events.jsonl"]), \
				contextlib.redirect_stderr(error), self.assertRaises(SystemExit) as failure:
			audit.main()
		self.assertEqual(failure.exception.code, 2)
		self.assertIn("requires --userpriv-log", error.getvalue())

	def test_all_tracks_requires_merge_evidence(self):
		error = io.StringIO()
		args = ["pms_audit", "--all-tracks", "--events", "events.jsonl", "--userpriv-log", "priv.log"]
		with patch("sys.argv", args), contextlib.redirect_stderr(error), self.assertRaises(SystemExit) as failure:
			audit.main()
		self.assertEqual(failure.exception.code, 2)
		self.assertIn("requires --guest-log", error.getvalue())

	def test_full_inventory(self):
		keys, cases, counts = audit.reconcile(self.prior, self.queue)
		self.assertEqual(len(keys), 1056)
		self.assertEqual(counts["guest"], 24)
		self.assertEqual(counts["manager"], 589)
		for api in "789":
			self.assertEqual(sum(case == f"TestPMSDependencyFlagDomain/{api}" for _, case in cases), 2)
			self.assertFalse(any(case.startswith("TestPMSGuest") for _, case in cases))

	def test_invalid_mapping(self):
		for field, value in (("Scope", "Introduction"), ("Line", "99"), ("Evidence", ""),
				("Evidence", "TestMissing"), ("Evidence", "TestPMSProfileStacking/9"),
				("Evidence", "TestPMSGuestLabels/7")):
			with self.subTest(field=field, value=value), self.assertRaises(ValueError):
				audit.reconcile([self.prior[0] | {field: value}, *self.prior[1:]], self.queue)
		with self.assertRaises(ValueError):
			audit.reconcile(self.prior + self.prior[:1], self.queue)

	def test_events_bind_package_and_case(self):
		def event(action, package="internal/portage"):
			return json.dumps(dict(Package="github.com/airencracken/arise/" + package,
				Action=action, Test="TestExample/9")) + "\n"
		want = {("internal/portage", "TestExample/9")}
		passed = event("pass")
		audit.results(io.StringIO(passed), want)
		for data in ("", event("pass", "other"), passed * 2, event("skip") + passed, passed + event("fail")):
			with self.subTest(data=data), self.assertRaises(ValueError):
				audit.results(io.StringIO(data), want)

	def test_table_observations(self):
		case = ("internal/phaseproto", "TestPMSPipeline/9/last")
		index = {("9", "12.7", "EAPI", "Supports pipestatus?"): (case, "Yes", "observed")}
		row = dict(eapi="9", table="12.7", row="EAPI", column="Supports pipestatus?", value="Yes", kind="observed")

		def event(action, test=case[1], data=row):
			line = "  error_commands_test.go:12: PMS_TABLE " + json.dumps(data) + "\n"
			return json.dumps(dict(Package=case[0], Test=test, Action=action, Output=line)) + "\n"

		passed, probe = event("pass"), event("output")
		self.assertEqual(audit.results([probe, passed], set(), index), [row])
		for events in ([probe], [passed], [probe, probe, passed], [event("skip"), probe, passed],
				[event("output", "TestPMSPipeline/9/success"), passed]):
			with self.subTest(events=events), self.assertRaises(ValueError):
				audit.results(events, set(), index)
		for delta in ({"value": "No"}, {"kind": "inactive"}, {"row": []}, {"other": "unknown"}, {"eapi": "8"}):
			with self.subTest(delta=delta), self.assertRaises(ValueError):
				audit.results([event("output", data=row | delta), passed], set(), index)

	def test_section_boundaries_and_occurrences(self):
		source = audit.Source("7")
		source.feed('must <a id="x1-120002.1"></a>must <b>shall</b>\nshould'
			'<h2 class="appendixHead">must</h2>')
		self.assertEqual(source.keys, {("7", "2.1", "1", "1", "must"), ("7", "2.1", "1", "2", "shall"),
			("7", "2.1", "2", "1", "should")})

	def test_caption_inventory(self):
		row = {"Kind": "Table", "7": "-", "8": "7.3-4", "9": "7.3,7.4", "Related PMS tests": "FetchRequests"}
		headings, tests = audit.structures([row])
		self.assertEqual(headings["7"], set())
		self.assertEqual(headings["9"], {("Table", "7.3"), ("Table", "7.4")})
		self.assertEqual(headings["8"], headings["9"])
		self.assertEqual(len(tests), 28)
		for rows in ([row, row], [row | {"8": "7.4-3"}], [row | {"Related PMS tests": ""}],
				[row | {"Related PMS tests": "Missing"}]):
			with self.assertRaises(ValueError):
				audit.structures(rows)

	def test_longtable(self):
		source = audit.Source("9")
		source.feed('<a id="x1-11100011.1"></a><caption class="longtable"><span class="id">Table&nbsp;11.2:</span></caption>')
		self.assertEqual(source.captions, {("Table", "11.2")})

	def test_guest_run(self):
		passes = [f"--- PASS: TestPMSGuest{kind}/{api} (0.02s)" for api in "789" for kind in ("Labels", "Ownership")]
		log = "\r\n".join(["SELinux enforcing 1", *passes, "PASS"])
		audit.guest_results(log)
		for bad in (log.replace("enforcing 1", "enforcing 0"), log.replace(passes[-1], ""),
				log.replace("PASS:", "SKIP:", 1), log + "\n" + passes[-1], log + "\nFAIL"):
			with self.assertRaises(ValueError):
				audit.guest_results(bad)
