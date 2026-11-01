#!/usr/bin/env python3
from pathlib import Path


def main() -> None:
    Path("report.md").write_text("# Report\n\nok\n", encoding="utf-8")


if __name__ == "__main__":
    main()
