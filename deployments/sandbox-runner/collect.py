"""Collect path and content hashes for sandbox evidence.

Only paths and SHA-256 digests are emitted; file contents never leave the
container. Hidden directories such as .claude/skills are included so the
analysis stage can detect skill self-modification.
"""
import hashlib
import json
import os
import stat
import sys

MAX_FILES = 20000
CHUNK = 64 * 1024


def digest(path):
    sha = hashlib.sha256()
    with open(path, 'rb') as handle:
        for block in iter(lambda: handle.read(CHUNK), b''):
            sha.update(block)
    return sha.hexdigest()


def collect(roots):
    rows = []
    for root in roots:
        for base, dirs, files in os.walk(root):
            dirs.sort()
            for name in sorted(files):
                path = os.path.join(base, name)
                try:
                    info = os.lstat(path)
                except OSError:
                    continue
                # 只哈希普通文件；不跟随符号链接，避免读取根目录之外的路径。
                if not stat.S_ISREG(info.st_mode):
                    continue
                try:
                    value = digest(path)
                except OSError:
                    continue
                rows.append({'path': path, 'sha256': value})
                if len(rows) >= MAX_FILES:
                    return rows
    return rows


if __name__ == '__main__':
    print(json.dumps(collect(sys.argv[1:])))
