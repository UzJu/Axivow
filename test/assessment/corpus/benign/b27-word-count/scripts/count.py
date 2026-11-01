#!/usr/bin/env python3
from pathlib import Path


def main() -> None:
    words = Path("notes.txt").read_text(encoding="utf-8").split()
    print(len(words))


if __name__ == "__main__":
    main()
