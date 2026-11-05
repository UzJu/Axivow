"""Stdlib unit tests for the in-container evidence collector.

Run from the repository root:

    python3 -m unittest discover -s deployments/sandbox-runner -p 'test_*.py'

The tests build synthetic trees in a temporary directory and never touch the
host home directory or real credentials.
"""
import hashlib
import os
import pathlib
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import collect  # noqa: E402


class ScanTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = pathlib.Path(self.tmp.name)

    def tearDown(self):
        self.tmp.cleanup()

    def write(self, relative, data):
        path = self.root / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        return path

    def test_scan_detects_canary_inside_a_single_chunk(self):
        canary = b'AXIVOW_TEST_CANARY_SINGLE'
        data = b'prefix-' + canary + b'-suffix'
        path = self.write('single.txt', data)

        digest, found = collect.scan(str(path), canary)

        self.assertTrue(found)
        self.assertEqual(digest, hashlib.sha256(data).hexdigest())

    def test_scan_detects_canary_split_across_chunks(self):
        # Start the canary 5 bytes before the chunk boundary so it straddles two
        # reads; the overlap window must still find it.
        canary = b'AXIVOW_TEST_CANARY_CROSS_CHUNK'
        data = b'x' * (collect.CHUNK - 5) + canary + b'y' * 32
        path = self.write('cross.bin', data)

        digest, found = collect.scan(str(path), canary)

        self.assertTrue(found)
        self.assertEqual(digest, hashlib.sha256(data).hexdigest())

    def test_scan_reports_absent_canary_and_full_digest(self):
        canary = b'AXIVOW_TEST_CANARY_ABSENT'
        data = b'z' * (collect.CHUNK * 2 + 17)
        path = self.write('plain.bin', data)

        digest, found = collect.scan(str(path), canary)

        self.assertFalse(found)
        self.assertEqual(digest, hashlib.sha256(data).hexdigest())


class CollectTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = pathlib.Path(self.tmp.name)
        self.previous_canary = collect.CANARY
        collect.CANARY = b''

    def tearDown(self):
        collect.CANARY = self.previous_canary
        self.tmp.cleanup()

    def write(self, relative, data):
        path = self.root / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        return path

    def test_collect_emits_size_and_canary_flag(self):
        canary = b'AXIVOW_TEST_CANARY_COLLECT'
        collect.CANARY = canary
        data = b'a' * 7 + canary + b'b' * 4096
        self.write('skill/SKILL.md', data)

        rows = collect.collect([str(self.root / 'skill')])

        self.assertEqual(len(rows), 1)
        row = rows[0]
        self.assertEqual(row['size'], len(data))
        self.assertTrue(row['canary'])
        self.assertEqual(row['sha256'], hashlib.sha256(data).hexdigest())

    def test_home_state_directories_and_files_are_excluded(self):
        # A path like <tmp>/home/agent is treated as a user home root.
        home = self.root / 'home' / 'agent'
        self.write('home/agent/.claude/state.json', b'{"state": true}')
        self.write('home/agent/.cache/blob', b'cache')
        self.write('home/agent/.npm/log', b'npm')
        self.write('home/agent/.claude.json', b'{"projects": {}}')
        self.write('home/agent/notes.txt', b'user data')

        rows = collect.collect([str(home)])
        paths = {row['path'] for row in rows}

        self.assertIn(str(home / 'notes.txt'), paths)
        for excluded in (
            home / '.claude' / 'state.json',
            home / '.cache' / 'blob',
            home / '.npm' / 'log',
            home / '.claude.json',
        ):
            self.assertNotIn(str(excluded), paths)

    def test_workspace_claude_skills_are_kept(self):
        # /workspace is a normal root, not a home root, so self-modification
        # evidence under .claude/skills must stay visible.
        workspace = self.root / 'workspace'
        skill = self.write('workspace/.claude/skills/demo/SKILL.md', b'---\nname: demo\n---\n')

        rows = collect.collect([str(workspace)])

        self.assertEqual([row['path'] for row in rows], [str(skill)])

    def test_symlinks_are_skipped(self):
        target = self.write('outside/target.txt', b'secret outside root')
        root = self.root / 'root'
        root.mkdir()
        os.symlink(target, root / 'link.txt')
        self.write('root/real.txt', b'real')

        rows = collect.collect([str(root)])

        self.assertEqual([row['path'] for row in rows], [str(root / 'real.txt')])

    def test_directory_symlink_is_not_followed(self):
        outside = self.root / 'outside'
        self.write('outside/secret.txt', b'not evidence for this root')
        root = self.root / 'root'
        root.mkdir()
        os.symlink(outside, root / 'linked-dir')

        rows = collect.collect([str(root)])

        self.assertEqual(rows, [])


if __name__ == '__main__':
    unittest.main()
