#!/usr/bin/env python3
from pathlib import Path


def main() -> None:
    text = Path("commits.txt").read_text(encoding="utf-8")
    print("摘要：", text.strip().splitlines()[0])


if __name__ == "__main__":
    main()
