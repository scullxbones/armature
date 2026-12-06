#!/bin/sh
# Run golangci-lint only at the pinned version, with a cache per checkout.
#
# Usage: scripts/run-golangci-lint.sh <pinned-version> [golangci-lint run args...]
# Every lint entry point (make lint, scripts/check-fast.sh) goes through here so
# a different golangci-lint on PATH fails loudly instead of linting with other
# rules. The cache lives under this worktree's git dir so parallel worktrees do
# not share one cache lock.

set -eu

want=${1:?usage: run-golangci-lint.sh <pinned-version> [args...]}
shift

if ! command -v golangci-lint >/dev/null 2>&1; then
	echo "FAIL: golangci-lint not found. Install $want with: make install-golangci-lint-release" >&2
	exit 1
fi

got=$(golangci-lint version --short --color never 2>/dev/null | tr -d '[:space:]')
if [ "${got#v}" != "${want#v}" ]; then
	echo "FAIL: golangci-lint '$got' is not the pinned $want (make print-tool-versions)." >&2
	echo "Install that release with: make install-golangci-lint-release" >&2
	exit 1
fi

cache="$(git rev-parse --absolute-git-dir)/golangci-lint-cache"
mkdir -p "$cache"
XDG_CACHE_HOME=$cache exec golangci-lint run "$@"
