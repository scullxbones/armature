#!/usr/bin/env bash
# Run internal/evalstore tests while iterating, before the publish gate.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
go test ./internal/evalstore
