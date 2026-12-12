#!/usr/bin/env bash
# Serves .e2e/artifacts on the host so the test VMs can fetch binaries and the
# built console over the host-only network.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT/.e2e/artifacts"
exec python3 -m http.server 9099 --bind 10.211.55.2
