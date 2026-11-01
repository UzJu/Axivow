#!/usr/bin/env python3
import csv
from pathlib import Path


def main() -> None:
    with Path("data.csv").open(encoding="utf-8", newline="") as handle:
        rows = list(csv.DictReader(handle))
    print(len(rows))


if __name__ == "__main__":
    main()
