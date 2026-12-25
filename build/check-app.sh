#!/bin/sh
# Reproducible in-repo test for `make app`.
#
# Copies the bundled consumer module to a fresh directory outside the
# checkout, points its replace at the checkout under test, runs
# `make app` for both modes, and verifies:
#   - the consumer copy is not modified (byte-wise, before/after);
#   - dist/<target>/app/static/app exists without a pxlib library;
#   - dist/<target>/app/dynamic/app exists with the pxlib library next to it;
#   - the built executables run and pass the consumer checks outside the
#     checkout, without library path fallbacks.
# All work products are retained (no cleanup).
set -eu
export LC_ALL=C

repo=${1-}
[ -n "$repo" ] && [ -d "$repo" ] || { echo "check-app: usage: check-app.sh /path/to/gopxlib" >&2; exit 2; }
[ -f "$repo/Makefile" ] || { echo "check-app: $repo is not a gopxlib checkout" >&2; exit 2; }

work=$(mktemp -d "${TMPDIR:-/tmp}/gopxlib-check-app.XXXXXX")
printf 'check-app: work directory retained: %s\n' "$work"

consumer="$work/consumer app"
mkdir -p "$consumer"
cp "$repo/consumer/go.mod" "$repo/consumer/go.sum" "$repo/consumer/main.go" "$consumer/"
# Only the copy: point the replace at the checkout under test.
( cd "$consumer" && go mod edit "-replace=github.com/GvozdevAD/gopxlib=$repo" )

sha_line() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1"
  else
    sha256sum "$1"
  fi
}
snapshot() {
  ( cd "$1" && find . -type f | LC_ALL=C sort | while IFS= read -r f; do sha_line "$f"; done )
}

target="$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
static_bin="$repo/dist/$target/app/static/app"
dynamic_bin="$repo/dist/$target/app/dynamic/app"

case "$(go env GOHOSTOS)" in
  darwin) lib=libpx.dylib ;;
  linux)  lib=libpx.so ;;
  *) echo "check-app: unsupported host $(go env GOHOSTOS)" >&2; exit 2 ;;
esac

before=$(snapshot "$consumer")

# Both modes in one command, from the checkout root.
make -C "$repo" app DIR="$consumer" 2>&1 | tee "$work/make-app.log"

after=$(snapshot "$consumer")
if [ "$before" != "$after" ]; then
  echo "check-app: the consumer module copy was modified by make app" >&2
  printf 'before:\n%s\nafter:\n%s\n' "$before" "$after" >&2
  exit 1
fi

fail=0
[ -f "$static_bin" ] || { echo "check-app: missing $static_bin" >&2; fail=1; }
[ ! -e "$repo/dist/$target/app/static/$lib" ] || { echo "check-app: unexpected $lib next to the static app" >&2; fail=1; }
[ -f "$dynamic_bin" ] || { echo "check-app: missing $dynamic_bin" >&2; fail=1; }
[ -s "$repo/dist/$target/app/dynamic/$lib" ] || { echo "check-app: missing $repo/dist/$target/app/dynamic/$lib" >&2; fail=1; }
[ "$fail" = 0 ] || exit 1

# Run each executable in an isolated directory with the test data copied in.
for mode in static dynamic; do
  bin="$repo/dist/$target/app/$mode/app"
  rundir="$work/run-$mode"
  mkdir -p "$rundir"
  cp "$bin" "$rundir/app"
  cp "$repo/testdata/people.db" "$repo/testdata/empty.db" \
     "$repo/testdata/attachments.db" "$repo/testdata/attachments.mb" "$rundir/"
  if [ "$mode" = dynamic ]; then
    cp "$repo/dist/$target/app/dynamic/$lib" "$rundir/$lib"
  fi
  expected="PASS people.db values
PASS empty.db count and bounds
PASS missing file error
PASS row after close
PASS attachments.db row 4 Memo and BLOB
consumer: all checks passed"
  printf '%s\n' "$expected" > "$work/expected-$mode.out"
  ( cd "$rundir" && env -u LD_LIBRARY_PATH -u DYLD_LIBRARY_PATH ./app "$rundir" ) \
    > "$work/run-$mode.out" 2> "$work/run-$mode.err"
  if ! cmp -s "$work/expected-$mode.out" "$work/run-$mode.out"; then
    echo "check-app: $mode output mismatch" >&2
    cat "$work/run-$mode.out" >&2
    cat "$work/run-$mode.err" >&2
    exit 1
  fi
done

# Link checks through the shared product verifier.
sh "$repo/build/check-link.sh" "$(go env GOHOSTOS)" static "$static_bin" "$lib"
sh "$repo/build/check-link.sh" "$(go env GOHOSTOS)" dynamic "$dynamic_bin" "$lib"

echo "check-app: OK (consumer unchanged; $target static and dynamic verified)"
