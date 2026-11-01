#!/usr/bin/env bash
set -euo pipefail
mkdir -p release
cp -r ./dist ./release/app
tar -czf release/app.tar.gz -C release app
