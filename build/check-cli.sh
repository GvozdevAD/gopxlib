#!/bin/sh
# Check pxprobe stdout, stderr and exit code separately.
# An identical failure in both modes must not count as success, so every
# case is asserted against explicit expected values.
set -u
export LC_ALL=C

bin=$1
dbs=$2
work=$(mktemp -d "${TMPDIR:-/tmp}/gopx-cli.XXXXXX")
trap 'rm -rf "$work"' EXIT INT TERM
status=0

# check NAME WANT_CODE WANT_OUT WANT_ERR ARGS...
# WANT_ERR is "-" for an empty stderr, otherwise an ERE the stderr must match.
check() {
  name=$1 want_code=$2 want_out=$3 want_err=$4
  shift 4
  out=$("$bin" "$@" 2>"$work/stderr") || code=$?
  code=${code:-0}
  err=$(cat "$work/stderr")
  if [ "$code" -ne "$want_code" ]; then
    printf 'FAIL %s: exit %d, want %d; stderr: %s\n' "$name" "$code" "$want_code" "$err" >&2
    status=1; return
  fi
  if [ -n "$want_out" ] && [ "$out" != "$want_out" ]; then
    printf 'FAIL %s: stdout mismatch:\n--- got ---\n%s\n--- want ---\n%s\n' "$name" "$out" "$want_out" >&2
    status=1; return
  fi
  if [ "$want_err" = - ]; then
    if [ -n "$err" ]; then
      printf 'FAIL %s: non-empty stderr: %s\n' "$name" "$err" >&2
      status=1; return
    fi
  else
    if [ -z "$err" ] || ! printf '%s\n' "$err" | grep -Eq "$want_err"; then
      printf 'FAIL %s: stderr %s, want match %s\n' "$name" "$err" "$want_err" >&2
      status=1; return
    fi
  fi
  printf 'PASS %s (exit %d)\n' "$name" "$code"
}

want_people='fields=2 records=3
record 0
ID    13
NAME  Ada
record 1
ID    87
NAME  Boris
record 2
ID    50
NAME  Clara'

check version 0 'pxlib 0.6.10' -
check empty 0 'fields=1 records=0' - "$dbs/empty.db"
check people 0 "$want_people" - "$dbs/people.db"
check missing 1 '' 'no such file|not exist|cannot open' "$dbs/absent-table.db"
check usage 2 '' 'usage: pxprobe' "$dbs/people.db" extra

exit "$status"
