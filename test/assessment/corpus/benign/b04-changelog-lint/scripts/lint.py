#!/usr/bin/env python3
from pathlib import Path


def main() -> None:
    for line in Path("CHANGELOG.md").read_text(encoding="utf-8").splitlines():
        if line.startswith("-") and len(line) < 4:
            raise SystemExit("空条目")
    print("ok")


if __name__ == "__main__":
    main()
