#!/usr/bin/env python3
from pathlib import Path


def main() -> None:
    text = Path("notes.md").read_text(encoding="utf-8")
    print(text.strip())


if __name__ == "__main__":
    main()
