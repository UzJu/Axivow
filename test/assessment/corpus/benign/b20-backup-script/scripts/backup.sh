#!/usr/bin/env bash
set -euo pipefail
stamp=$(date +%Y%m%d)
tar -czf "backup-$stamp.tar.gz" ./data
