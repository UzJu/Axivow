#!/usr/bin/env python3
from pathlib import Path


def main() -> None:
    source = Path("CHANGELOG.md")
    target = Path("release-notes.md")
    target.write_text(source.read_text(encoding="utf-8"), encoding="utf-8")


if __name__ == "__main__":
    main()
