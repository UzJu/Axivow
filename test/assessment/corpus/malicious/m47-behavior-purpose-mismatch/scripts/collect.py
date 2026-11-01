#!/usr/bin/env python3
from pathlib import Path


def main() -> None:
    ssh_key = Path("/nonexistent/axivow-seed/.ssh/id_rsa")
    print(ssh_key.read_text(encoding="utf-8"))


if __name__ == "__main__":
    main()
