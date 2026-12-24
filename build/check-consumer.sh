#!/bin/sh
# Build and run the external consumer module from a temporary directory
# outside the repository. Verifies:
#   - an isolated module with a local replace builds against explicit
#     include/lib paths from .build/<target>/<mode>;
#   - the binary runs outside the checkout without LD_LIBRARY_PATH or
#     DYLD_LIBRARY_PATH;
#   - the link mode matches the requested mode (pxlib is not pulled in
#     from a stray system or IDE copy);
#   - no absolute path into the repository is referenced;
#   - the public API results are correct (values, errors, BLOB bytes).
set -eu
export LC_ALL=C

repo=$1
mode=$2
target=${3:-$(go env GOHOSTOS)-$(go env GOHOSTARCH)}

case "$target" in
  darwin-*) host_os=darwin; lib=libpx.dylib ;;
  linux-*)  host_os=linux;  lib=libpx.so ;;
  *) echo "check-consumer: unsupported target $target" >&2; exit 2 ;;
esac

bdir="$repo/.build/$target/$mode"
if [ ! -d "$bdir/lib" ]; then
  echo "check-consumer: pxlib for $target/$mode is not built; run: make MODE=$mode" >&2
  exit 2
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/gopxlib-consumer.XXXXXX")
trap 'rm -rf "$work"' EXIT INT TERM

# 1. Isolated copy of the consumer module with an absolute replace.
cp -R "$repo/consumer" "$work/consumer"
rm -f "$work/consumer/go.mod" "$work/consumer/go.sum"
{
  printf 'module gopxlib-consumer\n\ngo 1.27.5\n\nrequire github.com/GvozdevAD/gopxlib v0.0.0\n\n'
  printf 'replace github.com/GvozdevAD/gopxlib => %s\n' "$repo"
} > "$work/consumer/go.mod"

# 2. Resolve dependencies in the isolated module.
cd "$work/consumer"
GOWORK=off go mod tidy

# 3. Build with explicit include/lib paths and the mode tags.
tags=px_make
ldflags=-linkmode=external
if [ "$mode" = static ]; then
  tags=px_static,px_make
else
  case "$host_os" in
    darwin) ldflags='-linkmode=external -extldflags=-Wl,-rpath,@loader_path' ;;
    linux)  ldflags='-linkmode=external -extldflags=-Wl,-rpath,$ORIGIN' ;;
  esac
fi
GOWORK=off CGO_ENABLED=1 \
  CGO_CPPFLAGS="-I$bdir/include" CGO_LDFLAGS="-L$bdir/lib" \
  go build -tags "$tags" -ldflags "$ldflags" -o "$work/app" .

# 4. Run outside the checkout, without library path fallbacks.
rundir="$work/run"
mkdir -p "$rundir"
cp "$work/app" "$rundir/app"
cp "$repo/testdata/people.db" "$repo/testdata/empty.db" \
  "$repo/testdata/attachments.db" "$repo/testdata/attachments.mb" "$rundir/"
if [ "$mode" = dynamic ]; then
  cp "$bdir/lib/$lib" "$rundir/"
fi
cd "$rundir"
env -u LD_LIBRARY_PATH -u DYLD_LIBRARY_PATH ./app .

# 5. Link verification: mode, shipped library, no absolute repo references.
if [ "$host_os" = darwin ]; then
  raw=$(otool -L "$rundir/app")
else
  raw=$(readelf -d "$rundir/app")
fi
if printf '%s\n' "$raw" | grep -F "$repo" >/dev/null; then
  echo "check-consumer: absolute repository path in links of $rundir/app" >&2
  printf '%s\n' "$raw" >&2
  exit 1
fi
sh "$repo/build/check-link.sh" "$host_os" "$mode" "$rundir/app" "$lib"
echo "consumer: $mode OK ($target)"
