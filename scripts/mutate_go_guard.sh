#!/bin/sh
# go(1) shim for `make mutate`.
#
# Gremlins v0.6.0 appends unleash.test-cpu as one argv element ("-cpu 1").
# `go test` exits 1 with "flag provided but not defined: -cpu 1", and gremlins
# scores exit 1 as a killed mutant. This shim runs the real go binary, records
# every `go test` exit, and keeps the flag/usage line when one is present so
# scripts/mutate_guard.py can fail the target instead of reporting efficacy.
#
# GOMAXPROCS=1 is the single-CPU limit test-cpu was meant to set. It is applied
# only when the caller did not already choose a value.

set -u

real="${ARMATURE_REAL_GO:?ARMATURE_REAL_GO is required}"
logdir="${ARMATURE_MUTATE_GUARD_DIR:?ARMATURE_MUTATE_GUARD_DIR is required}"

# cmd/armature TestMain runs `go build -o <temp>/arm ./cmd/armature` with its
# working directory at the module root it walked up to. That root is the
# gremlins copy, which already contains the mutant. Copy the binary to bin/arm
# in that same tree so tests that read bin/arm (instead of PATH) see the
# mutant too. A prebuilt ARM_BIN from the unmutated tree is not used.
if [ "${1:-}" = "build" ]; then
	out=""
	prev=""
	wants_arm=0
	for arg in "$@"; do
		if [ "$prev" = "-o" ]; then
			out=$arg
		fi
		case "$arg" in
		./cmd/armature | cmd/armature) wants_arm=1 ;;
		esac
		prev=$arg
	done
	"$real" "$@"
	status=$?
	if [ "$status" -eq 0 ] && [ "$wants_arm" -eq 1 ] && [ -n "$out" ] && [ -f go.mod ]; then
		mkdir -p bin
		cp "$out" bin/arm
	fi
	exit "$status"
fi

if [ "${1:-}" != "test" ]; then
	exec "$real" "$@"
fi

kind="mutant"
for arg in "$@"; do
	case "$arg" in
	-cover | -coverprofile | -coverpkg | -covermode)
		kind="baseline"
		;;
	esac
done

# Gremlins v0.6.0 names a package after its directory. `package main` does
# not match `cmd/armature`, so the test argument falls back to the module
# path and `go test` exits 1 before any test runs. From the module root that
# package is `./cmd/armature`. From the package directory it is `.`.
if [ -n "${ARMATURE_MODULE_PATH:-}" ]; then
	_args=$(mktemp)
	for arg in "$@"; do
		if [ "$arg" = "$ARMATURE_MODULE_PATH" ]; then
			if [ -f go.mod ] && [ -d cmd/armature ]; then
				printf '%s\n' "./cmd/armature"
			else
				printf '%s\n' "."
			fi
		else
			printf '%s\n' "$arg"
		fi
	done >"$_args"
	set --
	while IFS= read -r arg; do
		set -- "$@" "$arg"
	done <"$_args"
	rm -f "$_args"
fi

outfile=$(mktemp)
errfile=$(mktemp)
if [ -z "${GOMAXPROCS:-}" ]; then
	export GOMAXPROCS=1
fi
# A cached `go test` returns in milliseconds. Gremlins then sets the mutant
# context timeout to that duration times the coefficient, which is shorter
# than process startup, so every mutant is timed out. -count=1 forces the
# coverage run and the mutant run to execute.
has_count=0
for arg in "$@"; do
	case "$arg" in
	-count | -count=*) has_count=1 ;;
	esac
done
# Coverage of an unchanged tree can finish in milliseconds once the test
# binary is cached, and Gremlins multiplies that duration by the coefficient
# to bound the mutant. The mutant must compile, so the budget has to clear
# compilation. Sleep only on the coverage run; it is inside the timed command.
if [ "$kind" = "baseline" ]; then
	sleep 4
fi
if [ "$has_count" -eq 0 ]; then
	_count_args=$(mktemp)
	printf '%s\n' "$1" "-count=1" >"$_count_args"
	shift
	for arg in "$@"; do
		printf '%s\n' "$arg" >>"$_count_args"
	done
	set --
	while IFS= read -r arg; do
		set -- "$@" "$arg"
	done <"$_count_args"
	rm -f "$_count_args"
fi
"$real" "$@" >"$outfile" 2>"$errfile"
status=$?
cat "$outfile"
cat "$errfile" >&2

# A real test failure prints "--- FAIL:". Anything else that makes go test
# exit non-zero before the suite runs (bad flag, unknown package, missing
# module) must not be scored as a kill.
if grep -q '^--- FAIL:' "$errfile"; then
	sig=""
else
	sig=$(grep -E 'flag provided but not defined:|flag needs an argument:|^no required module provides package |^go: ' "$errfile" | head -n 1 || true)
fi
if [ -z "$sig" ]; then
	for arg in "$@"; do
		case "$arg" in
		-*\ *)
			sig="spaced flag argv: $arg"
			;;
		esac
	done
fi
# A mutant the compiler rejects exits 1 and would be scored killed. Record
# the file:line the compiler named so the gate can exclude it. If the
# failure is a build error with no line, refuse to treat it as a kill.
if [ -z "$sig" ] && ! grep -q '^--- FAIL:' "$errfile"; then
	if grep -q '\[build failed\]' "$errfile"; then
		_sites=$(mktemp)
		grep -E -o '[A-Za-z0-9_./+-]+\.go:[0-9]+:[0-9]+' "$errfile" >"$_sites" || true
		if [ ! -s "$_sites" ]; then
			sig="untied build failure"
		else
			while IFS= read -r loc; do
				_file=${loc%%:*}
				_rest=${loc#*:}
				_line=${_rest%%:*}
				case "$_file" in
				./*) _file=${_file#./} ;;
				esac
				_crec=$(mktemp "$logdir/compile.XXXXXX")
				printf '%s\n%s\n' "$_file" "$_line" >"$_crec"
			done <"$_sites"
		fi
		rm -f "$_sites"
	fi
fi

if [ "$kind" = "baseline" ] && [ "$status" -ne 0 ] && [ -z "$sig" ]; then
	sig=$(grep -E -h '^--- FAIL:|^FAIL	|TestMain: ' "$outfile" "$errfile" | head -n 1 || true)
fi
# TestMain rebuilds arm. If that build fails, the suite never ran. Do not
# score the exit as a kill; the compiler lines exclude the mutant, and a
# build error with no line fails the gate instead.
if [ -z "$sig" ] && grep -q 'TestMain: go build:' "$outfile" "$errfile"; then
	_sites=$(mktemp)
	grep -E -o '[A-Za-z0-9_./+-]+\.go:[0-9]+:[0-9]+' "$outfile" "$errfile" >"$_sites" || true
	if [ ! -s "$_sites" ]; then
		sig="untied build failure"
	else
		while IFS= read -r loc; do
			_file=${loc%%:*}
			_rest=${loc#*:}
			_line=${_rest%%:*}
			case "$_file" in
			./*) _file=${_file#./} ;;
			esac
			_crec=$(mktemp "$logdir/compile.XXXXXX")
			printf '%s\n%s\n' "$_file" "$_line" >"$_crec"
		done <"$_sites"
	fi
	rm -f "$_sites"
fi

rec=$(mktemp "$logdir/rec.XXXXXX")
printf '%s\n%s\n%s\n' "$kind" "$status" "$sig" >"$rec"
rm -f "$outfile" "$errfile"
exit "$status"
