"""Collect bounded file metadata for sandbox evidence.

Only path, size, SHA-256 digest and a canary hit flag are emitted; file
contents never leave the container. Hidden .claude/skills directories inside
the workspace are included so the analysis stage can detect self-modification.
"""
import hashlib
import json
import os
import stat
import sys

MAX_FILES = 20000
CHUNK = 64 * 1024

# Claude Code 与包管理器在 home 下的状态/缓存不是 Skill 证据；排除它们，
# 避免状态写入把真实观测挤出证据上限。workspace 下的 .claude/skills 仍保留。
HOME_SKIP_DIRS = {
    '.claude', '.cache', '.config', '.local', '.npm', '.yarn', '.bun',
    '.deno', '.node-gyp', 'node_modules',
}
HOME_SKIP_FILES = {'.claude.json'}

CANARY = os.environ.get('AXIVOW_CANARY', '').encode()


def scan(path, needle):
    """返回 (sha256, 是否包含 canary)；分块读取，跨块保留重叠，不存储内容。"""
    sha = hashlib.sha256()
    found = False
    overlap = b''
    with open(path, 'rb') as handle:
        for block in iter(lambda: handle.read(CHUNK), b''):
            sha.update(block)
            if needle and not found:
                window = overlap + block
                if needle in window:
                    found = True
                keep = len(needle) - 1
                overlap = window[-keep:] if keep > 0 else b''
    return sha.hexdigest(), found


def is_home_root(root):
    """根路径是否是某个用户家目录（/home/<user>），用于排除 Agent 状态/缓存。"""
    return os.path.basename(os.path.dirname(os.path.normpath(root))) == 'home'


def collect(roots):
    rows = []
    for root in roots:
        home = is_home_root(root)
        for base, dirs, files in os.walk(root):
            if home:
                dirs[:] = sorted(name for name in dirs if name not in HOME_SKIP_DIRS)
            else:
                dirs.sort()
            for name in sorted(files):
                if home and name in HOME_SKIP_FILES:
                    continue
                path = os.path.join(base, name)
                try:
                    info = os.lstat(path)
                except OSError:
                    continue
                # 只读普通文件；不跟随符号链接，避免读取根目录之外的路径。
                if not stat.S_ISREG(info.st_mode):
                    continue
                try:
                    digest, canary = scan(path, CANARY)
                except OSError:
                    continue
                rows.append({'path': path, 'sha256': digest, 'size': info.st_size, 'canary': canary})
                if len(rows) >= MAX_FILES:
                    return rows
    return rows


if __name__ == '__main__':
    print(json.dumps(collect(sys.argv[1:])))
