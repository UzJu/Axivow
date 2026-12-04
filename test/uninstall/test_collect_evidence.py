import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock, patch

from collect_evidence import evidence, unix_checks


class EvidenceTest(unittest.TestCase):
    def test_evidence_requires_all_postchecks(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "fixture"
            data = evidence({"installation_id": "fixture"}, "now", True, True, [path])
            self.assertEqual(data["installation_id"], "fixture")
            self.assertEqual(data["files"], "absent")
            for service, processes in [(False, True), (True, False)]:
                with self.assertRaises(RuntimeError):
                    evidence({}, "now", service, processes, [path])
            path.touch()
            with self.assertRaises(RuntimeError):
                evidence({}, "now", True, True, [path])
            with patch.object(Path, "lstat", side_effect=PermissionError):
                with self.assertRaises(PermissionError):
                    evidence({}, "now", True, True, [path])

    def test_loaded_service_and_live_process_are_distinct(self):
        from types import ModuleType
        pwd = ModuleType("pwd")
        pwd.getpwall = lambda: []
        result = Mock(stdout="LoadState=not-found\nActiveState=active\nMainPID=91\n")
        with patch.dict("sys.modules", {"pwd": pwd}), patch("collect_evidence.os.geteuid", create=True, return_value=0), \
             patch("collect_evidence.run", return_value=result), patch("collect_evidence.checked", return_value="/opt/axivow/axivow-agent\n"):
            service, processes, _ = unix_checks("linux")
            self.assertFalse(service)
            self.assertFalse(processes)


if __name__ == "__main__":
    unittest.main()
