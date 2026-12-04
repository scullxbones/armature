#!/usr/bin/env bash
# Iterate on internal/evalstore before the change is ready to publish.
# Exit 0 when the package is green.

set -euo pipefail

cd "$(dirname "$0")/.."

unformatted="$(gofmt -l internal/evalstore || true)"
if [ -n "$unformatted" ]; then
	echo "FAIL: gofmt internal/evalstore" >&2
	printf '%s\n' "$unformatted" >&2
	exit 1
fi

go test ./internal/evalstore
