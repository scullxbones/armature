#!/usr/bin/env bash
# Iterate on internal/evalstore before the change is ready to publish.
# Exits 0 when the package tests pass.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

go test ./internal/evalstore
