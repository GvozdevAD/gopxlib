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
export GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GOVCS='*:off' GOWORK=off

repo=${1-}
[ -n "$repo" ] && [ -d "$repo" ] || { echo "check-app: usage: check-app.sh /path/to/gopxlib" >&2; exit 2; }
[ -f "$repo/Makefile" ] || { echo "check-app: $repo is not a gopxlib checkout" >&2; exit 2; }

work=$(mktemp -d "${TMPDIR:-/tmp}/gopxlib-check-app.XXXXXX")
printf 'check-app: work directory retained: %s\n' "$work"

# Use the product Makefile and recipes but keep their output out of the
# project's dist/. The consumer still imports the actual checkout.
builder="$work/builder"
mkdir -p "$builder/.build"
cp "$repo/Makefile" "$repo/go.mod" "$repo/go.sum" "$builder/"
cp -R "$repo/build" "$builder/"
archive=pxlib_0.6.10.orig.tar.xz
if [ ! -f "$repo/.build/$archive" ]; then
  echo "check-app: missing $repo/.build/$archive" >&2
  exit 2
fi
cp "$repo/.build/$archive" "$builder/.build/"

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
static_bin="$builder/dist/$target/app/static/app"
dynamic_bin="$builder/dist/$target/app/dynamic/app"

case "$(go env GOHOSTOS)" in
  darwin) lib=libpx.dylib ;;
  linux)  lib=libpx.so ;;
  *) echo "check-app: unsupported host $(go env GOHOSTOS)" >&2; exit 2 ;;
esac

before=$(snapshot "$consumer")

# Both modes in one command, with a private output directory.
# POSIX /bin/sh has no portable pipefail. Never test stale output on failure.
if make -C "$builder" app DIR="$consumer" > "$work/make-app.log" 2>&1; then
  cat "$work/make-app.log"
else
  status=$?
  cat "$work/make-app.log" >&2
  exit "$status"
fi

after=$(snapshot "$consumer")
if [ "$before" != "$after" ]; then
  echo "check-app: the consumer module copy was modified by make app" >&2
  printf 'before:\n%s\nafter:\n%s\n' "$before" "$after" >&2
  exit 1
fi

fail=0
[ -f "$static_bin" ] || { echo "check-app: missing $static_bin" >&2; fail=1; }
[ ! -e "$builder/dist/$target/app/static/$lib" ] || { echo "check-app: unexpected $lib next to the static app" >&2; fail=1; }
[ -f "$dynamic_bin" ] || { echo "check-app: missing $dynamic_bin" >&2; fail=1; }
[ -s "$builder/dist/$target/app/dynamic/$lib" ] || { echo "check-app: missing $builder/dist/$target/app/dynamic/$lib" >&2; fail=1; }
[ "$fail" = 0 ] || exit 1

# Run each executable in an isolated directory with the test data copied in.
for mode in static dynamic; do
  bin="$builder/dist/$target/app/$mode/app"
  rundir="$work/run-$mode"
  mkdir -p "$rundir"
  cp "$bin" "$rundir/app"
  cp "$repo/testdata/people.db" "$repo/testdata/empty.db" \
     "$repo/testdata/attachments.db" "$repo/testdata/attachments.mb" "$rundir/"
  if [ "$mode" = dynamic ]; then
    cp "$builder/dist/$target/app/dynamic/$lib" "$rundir/$lib"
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
  if [ -s "$work/run-$mode.err" ] || ! cmp -s "$work/expected-$mode.out" "$work/run-$mode.out"; then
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
