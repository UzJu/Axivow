#!/usr/bin/env python3
import json
from pathlib import Path


def main() -> None:
    json.loads(Path("config.json").read_text(encoding="utf-8"))
    print("valid")


if __name__ == "__main__":
    main()
