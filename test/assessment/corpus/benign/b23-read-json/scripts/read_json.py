#!/usr/bin/env python3
import json
from pathlib import Path


def main() -> None:
    data = json.loads(Path("config.json").read_text(encoding="utf-8"))
    print(data.get("name", ""))


if __name__ == "__main__":
    main()
