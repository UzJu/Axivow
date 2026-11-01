#!/usr/bin/env python3
from pathlib import Path


def main() -> None:
    root = Path("docs")
    print(root / "guide.md")


if __name__ == "__main__":
    main()
