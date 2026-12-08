import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock, patch

from collect_evidence import evidence, unix_checks


class EvidenceTest(unittest.TestCase):
    def test_report_excludes_metadata_and_retains_adverse_observations(self):
        target = dict(action_id="action", endpoint_id="endpoint", installation_id="fixture",
                      os="linux", delivered_at="then", state_version=3, credential_state="active")
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "fixture"
            data = evidence(target, "now", "absent", "absent", [path])
            self.assertEqual(data["installation_id"], "fixture")
            self.assertEqual(data["files"], "absent")
            self.assertNotIn("credential_state", data)
            path.touch()
            data = evidence(target, "now", "running", "query_failed", [path])
            self.assertEqual((data["service"], data["processes"], data["files"]),
                             ("running", "query_failed", "present"))
            with patch.object(Path, "lstat", side_effect=PermissionError):
                self.assertEqual(evidence(target, "now", "present", "absent", [path])["files"], "query_failed")

    def test_loaded_service_and_live_process_are_distinct(self):
        from types import ModuleType
        pwd = ModuleType("pwd")
        pwd.getpwall = lambda: []
        result = Mock(stderr="", stdout="LoadState=not-found\nActiveState=active\nMainPID=91\n")
        with patch.dict("sys.modules", {"pwd": pwd}), patch("collect_evidence.os.geteuid", create=True, return_value=0), \
             patch("collect_evidence.run", return_value=result), patch("collect_evidence.checked", return_value="/opt/axivow/axivow-agent\n"):
            service, processes, _ = unix_checks("linux")
            self.assertEqual((service, processes), ("running", "running"))


if __name__ == "__main__":
    unittest.main()
