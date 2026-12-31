"""Offline regression checks for the snapshot guest and host evidence."""
import hashlib
import json
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import patch

host = runpy.run_path(str(Path(__file__).with_name("check-stage-snapshots.py")))
guest = runpy.run_path(str(Path(__file__).with_name("stage-snapshot.py")))


class SnapshotsTest(unittest.TestCase):
    def test_require_exact_distfile_and_hash(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "pv-1.tar.gz"
            path.write_bytes(b"payload")
            row = f"DIST {path.name} 7 BLAKE2B unused SHA512 {hashlib.sha512(b'payload').hexdigest()}"
            check = host["check_source"]
            check(path, row)
            for bad in ("", row.replace(".gz", ".gz.asc"), row + "\n" + row,
                        row.replace(" 7 ", " 2 "), row.replace("SHA512", "SHA256")):
                with self.subTest(manifest=bad), self.assertRaises(ValueError):
                    check(path, bad)
            path.write_bytes(b"payloAd")
            with self.assertRaises(ValueError):
                check(path, row)

    def test_reject_unverified_or_unexpected_source_plan(self):
        preview = guest["preview"]
        action = dict(cpv="sys-apps/pv-1.10.4", domain="ROOT", repository="gentoo", merge_type="source")
        plan = dict(complete=True, resolution=dict(verified=True), conflicts=[], actions=[action])

        def call(data):
            with patch.dict(preview.__globals__, {"run": lambda *args: json.dumps(data)}):
                return preview("--pretend", "install", "sys-apps/pv")

        self.assertEqual(call(plan), [action["cpv"]])
        for changes in (dict(complete=False), dict(resolution=dict(verified=False)), dict(conflicts=["missing"]),
                        dict(deferred_updates=[action]), dict(uninstall=[action]), dict(error="bad input"),
                        dict(actions=[dict(action, domain="BROOT")]), dict(actions=[dict(action, repository="overlay")]),
                        dict(actions=[dict(action, merge_type="binary")])):
            with self.subTest(changes=changes), self.assertRaises(RuntimeError):
                call(dict(plan, **changes))

    def test_emerge_versions_and_incomplete_output(self):
        preview = guest["emerge_preview"]

        def parse(text):
            with patch.dict(preview.__globals__, {"run": lambda *args: text}), patch("builtins.print"):
                return preview("@world")

        text = ("[ebuild     UD ] sys-apps/portage-3.0.83-r2::gentoo [3.0.83-r3::gentoo] 0 KiB\n"
                "[ebuild  NS    ] sys-devel/gcc-16.2.1:16::gentoo [15.3.0:15::gentoo] 100 KiB\n")
        self.assertEqual(parse(text + "Total: 2 packages"), ["sys-apps/portage-3.0.83-r2", "sys-devel/gcc-16.2.1"])
        for bad in (text, text + "Total: 3 packages", "[binary] sys-apps/tool-1\nTotal: 1 package"):
            with self.subTest(output=bad), self.assertRaises(RuntimeError):
                parse(bad)

    def test_installer_checks_do_not_use_portage_as_the_oracle(self):
        verify = host["verify_install_tools"]
        tools = ["app-eselect/eselect-pinentry-0.7.5", "sys-apps/shadow-4.20.5"]
        account = "acct-group/root-0-r2"
        probe = dict(arise=tools, emerge=[], explicit=tools[::-1], account=tools,
                     recorded_account=[], changed_accounts=["=" + account])
        verify(tools, probe)
        for changes in (dict(arise=tools[:1]), dict(account=[]), dict(arise=tools + [account]),
                        dict(recorded_account=tools), dict(changed_accounts=[]), dict(explicit=tools * 2)):
            with self.subTest(changes=changes), self.assertRaises(ValueError):
                verify(tools, dict(probe, **changes))
        # Even complete agreement cannot excuse skipping the installer.
        with self.assertRaises(ValueError):
            verify([], dict(probe, arise=[], account=[], explicit=[]))

    def test_boot_requires_the_expected_transition_and_comparison(self):
        old, new = host["VERSIONS"]
        lines = ["LAB boot 33b51cfd-46dc-431c-ad11-104dffde8058", "LAB snapshot " + host["DATES"][1],
                 "LAB verified " + new, 'LAB world ["sys-apps/demo-2"]', 'LAB emerge []',
                 "LAB passed systemd 3", "Firecracker exiting successfully"]
        log = "\r\n".join(lines)
        verify = host["verify"]
        self.assertEqual(verify(log, "systemd", 3)["world"], ["sys-apps/demo-2"])
        with self.assertRaisesRegex(ValueError, "pinentry"):
            verify(log.replace("systemd", "openrc"), "openrc", 3)
        for line in lines:
            with self.subTest(missing=line), self.assertRaises((ValueError, RuntimeError)):
                verify(log.replace(line, ""), "systemd", 3)
        for bad in (log.replace(new, old), log + "\nLAB world []", log + "\nLAB failed",
                    log + "\nKernel panic", log.replace("LAB emerge []", "LAB emerge {}")):
            with self.subTest(log=bad), self.assertRaises((ValueError, RuntimeError)):
                verify(bad, "systemd", 3)


if __name__ == "__main__":
    unittest.main()
