#!/usr/bin/env python3
"""Backward-compatible entry point for the Claude Code version matrix."""

from pathlib import Path
import runpy
import sys


if __name__ == "__main__":
    matrix = runpy.run_path(str(Path(__file__).with_name("agent-version-matrix.py")))
    sys.exit(matrix["main"](fixed_product="claude-code"))
