"""Reject misleading benchmark results before counting a task as successful."""
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from bench_admin import Fixture, Trial, moved_rule, suggestion


class AdminBenchTest(unittest.TestCase):
    def test_unverified_trials_and_approval(self):
        item = dict(kind="mask-exception", verified=False, status="unverified", requires_approval=True)
        plan = dict(complete=False, conflicts=["mask"], repair_suggestions=[item])
        self.assertEqual(suggestion(plan, "mask-exception", None), item)
        with self.assertRaises(ValueError):
            suggestion(plan, "mask-exception", 1)
        with self.assertRaises(ValueError):
            suggestion(dict(plan, plan_sha256="unexpected"), "mask-exception", None)

    def test_wrong_location_never_edited(self):
        with tempfile.TemporaryDirectory() as d:
            f = Fixture(Path(d))
            f.openmp()
            path = f.config / "package.accept_keywords/llama"
            source = path.read_bytes()
            item = dict(kind="stale-keyword-rule", requires_approval=True, status="verified", verified=True,
                        impact=dict(installs=3, removals=0), source=dict(path=str(path), line=1),
                        proposed_change=dict(family="package.accept_keywords", before="sci-misc/llama-cpp ~amd64",
                                             after="sci-ml/llama-cpp ~amd64"))
            plan = dict(complete=False, conflicts=["slot"], repair_suggestions=[item],
                        conflict_details=[dict(kind="slot-conflict", package="llvm-runtimes/openmp")])
            trial = Trial(f, "arise", "json", "arise", "journal")
            output = json.dumps(plan).encode()
            with patch.object(f, "run", return_value=subprocess.CompletedProcess([], 1, output, b"error")):
                with self.assertRaisesRegex(ValueError, "wrong source"):
                    moved_rule(trial, False)
            self.assertEqual(path.read_bytes(), source)
            self.assertEqual(trial.row["output_bytes"], len(output) + 5)
            self.assertEqual(trial.row["policy_edits"], 0)

    def test_successful_exit_is_insufficient(self):
        with tempfile.TemporaryDirectory() as d:
            f = Fixture(Path(d))
            trial = Trial(f, "portage", "text", None, "clean")
            for text in (b"", b"[ebuild N] app-misc/demo-2\n[uninstall] app-misc/other-1\n"):
                with patch.object(f, "run", return_value=subprocess.CompletedProcess([], 0, text, b"")):
                    with self.assertRaises(ValueError):
                        trial.finish(["-p", "app-misc/demo"], ["app-misc/demo-2"])
            self.assertEqual(trial.row["commands"], 2)
            self.assertNotIn("outcome", trial.row)


if __name__ == "__main__":
    unittest.main()
