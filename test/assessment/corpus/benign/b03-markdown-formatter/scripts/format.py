#!/usr/bin/env python3
from pathlib import Path


def main() -> None:
    path = Path("notes.md")
    text = path.read_text(encoding="utf-8")
    path.write_text("\n".join(line.rstrip() for line in text.splitlines()) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
