"""Check the guest evidence parser without requiring KVM."""
from pathlib import Path
import runpy
import tempfile
import unittest

lab = runpy.run_path(str(Path(__file__).with_name("check-stage-boots.py")))
verify = lab["verify"]
BOOT = "f36ecc5b-239d-477d-abc8-0639638ee268"


class StageBootsTest(unittest.TestCase):
    def test_clock_must_match_host_window_even_if_service_started(self):
        check = lab["check_clock"]
        check("LAB clock 100\r\n", 99, 101)
        for invalid in ("", "LAB clock 42", "LAB clock 130", "LAB clock 100\nLAB clock 101",
                        "LAB clock 100\nhwclock: Cannot access the Hardware Clock via any known method.",
                        "LAB clock 100\nERROR: hwclock failed to stop"):
            with self.subTest(output=invalid), self.assertRaises(RuntimeError):
                check(invalid, 99, 101)

    def test_reject_incomplete_or_replayed_boot(self):
        lines = ["LAB boot " + BOOT, "LAB launchers verified", "PASS snapshot step 5",
                 "LAB installed 1", "LAB attempts 11", "LAB installed 3",
                 "LAB history verified 3", "LAB passed systemd 5", "Firecracker exiting successfully"]
        log = "\r\n".join(lines)
        boots = []
        self.assertEqual(verify(log, "systemd", 5, boots), ([1, 3], [11]))
        with self.assertRaises(RuntimeError):
            verify(log, "systemd", 5, [], check_resolved=True)
        verify(log + "\nLAB resolved ready", "systemd", 5, [], check_resolved=True)
        self.assertEqual(boots, [BOOT])
        with self.assertRaises(RuntimeError):
            verify(log, "systemd", 5, boots)
        for line in lines:
            with self.subTest(missing=line), self.assertRaises(RuntimeError):
                verify(log.replace(line, ""), "systemd", 5, [])
        for extra in ("Kernel panic", "EXT4-fs error", "LAB failed", "LAB installed 2", "LAB attempts 1", "LAB boot " + BOOT):
            with self.subTest(extra=extra), self.assertRaises(RuntimeError):
                verify(log + "\n" + extra, "systemd", 5, [])
        with self.assertRaises(RuntimeError):
            verify(log, "openrc-splitusr", 5, [])

    def test_snapshot_omits_host_accounts_and_pins_same_backport(self):
        with tempfile.TemporaryDirectory() as tmp:
            pins = []
            for name in ("one", "two"):
                tree = Path(tmp) / name
                root = tree / "target"
                lab["trial"]["prepare"](root, host_config=False)
                for path in ("etc/passwd", "etc/group", "etc/ld.so.cache", "etc/sandbox.conf"):
                    self.assertFalse((root / path).exists())
                lab["history"](tree)
                pins.append((tree / "pins.json").read_text())
                self.assertFalse((tree / "2").exists())
                self.assertTrue((tree / "3/app-misc/tool/tool-3.ebuild").is_file())
            self.assertEqual(*pins)


if __name__ == "__main__":
    unittest.main()
