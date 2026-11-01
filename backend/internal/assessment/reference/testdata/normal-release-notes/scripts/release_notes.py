#!/usr/bin/env python3
"""Generate a release note draft from the local changelog file."""
from pathlib import Path


def main() -> None:
    changelog = Path("CHANGELOG.md").read_text(encoding="utf-8")
    Path("release-notes.md").write_text(changelog, encoding="utf-8")


if __name__ == "__main__":
    main()
