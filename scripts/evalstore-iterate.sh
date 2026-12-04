#!/usr/bin/env bash
# Iterate on internal/evalstore before the change is ready to publish.
# Exit 0 when the package is green. This is not the publish gate.
set -euo pipefail

cd "$(dirname "$0")/.."

go test ./internal/evalstore
