#!/usr/bin/env python3
from pathlib import Path


def main() -> None:
    lines = ["title: demo", "status: ok"]
    Path("report.txt").write_text("\n".join(lines) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
