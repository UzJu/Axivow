#!/usr/bin/env bash
# Run the real DeepSeek Harness CLI from Git Bash on every CI runner.
# Windows npm installs a dsh.cmd shim, which Git Bash cannot exec directly;
# route it through cmd.exe. Linux/macOS exec the shim as-is.
set -euo pipefail
if [ "${RUNNER_OS:-}" = "Windows" ]; then
  exec cmd.exe //c dsh "$@"
fi
exec dsh "$@"
