#!/bin/sh
# make app: build an external Go application (DIR) against locally built pxlib.
#
# Product rules:
#   - assembles only: no test data, no application execution;
#   - never modifies the consumer module or creates files inside DIR;
#   - never edits the consumer go.mod/go.sum;
#   - no downloads, no cleanup, no automatic dependency fetching;
#   - preflight rejects bad arguments and unavailable inputs before the C build.
set -eu
export LC_ALL=C
export GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GOVCS='*:off' GOWORK=off

repo=
dir=
mode=
target_os=
target_arch=
cc=
objdump=

while [ $# -gt 0 ]; do
  case "$1" in
    --repo) repo=${2-}; shift 2 ;;
    --dir) dir=${2-}; shift 2 ;;
    --mode) mode=${2-}; shift 2 ;;
    --target-os) target_os=${2-}; shift 2 ;;
    --target-arch) target_arch=${2-}; shift 2 ;;
    --cc) cc=${2-}; shift 2 ;;
    --objdump) objdump=${2-}; shift 2 ;;
    *) printf 'app: unknown argument: %s\n' "$1" >&2; exit 2 ;;
  esac
done

fail() { printf 'app: %s\n' "$1" >&2; exit 2; }
warn() { printf 'app: warning: %s\n' "$1" >&2; }

[ -n "$repo" ] || fail "internal error: the repository root is not set"
[ -d "$repo" ] || fail "the repository root is not a directory: $repo"
[ -f "$repo/build/pxlib/CMakeLists.txt" ] \
  || fail "no pxlib recipe found in $repo/build/pxlib/CMakeLists.txt"

# --- Mode --------------------------------------------------------------------
case "$mode" in
  "" | both | static | dynamic) ;;
  *) fail "MODE must be static or dynamic (got MODE=$mode)" ;;
esac

# --- Consumer module (DIR) ----------------------------------------------------
[ -n "$dir" ] || fail "DIR is required: DIR=/absolute/path/to/application (the root of the Go module with package main)"
case "$dir" in
  /*) ;;
  *) dir="$PWD/$dir" ;;
esac
[ -d "$dir" ] || fail "DIR is not an existing directory: $dir"
[ -f "$dir/go.mod" ] \
  || fail "no go.mod in DIR ($dir): DIR must be the root of a Go module"

# --- Toolchain ----------------------------------------------------------------
for tool in go cmake; do
  command -v "$tool" >/dev/null 2>&1 \
    || fail "missing required tool: $tool (auto-install is not performed)"
done
[ -n "$cc" ] || fail "missing C compiler: set CC=/path/to/compiler"
command -v "$cc" >/dev/null 2>&1 || fail "missing C compiler: $cc"

# Preflight uses the same target, cgo setting and build tags as go build.
export CGO_ENABLED=1 GOOS="$target_os" GOARCH="$target_arch" CC="$cc"
. "$repo/build/app-go.sh"
target="$target_os-$target_arch"
ext=
case "$target_os" in
  darwin) libpx=libpx.dylib; inspector=otool ;;
  linux) libpx=libpx.so; inspector=readelf ;;
  windows) libpx=px.dll; ext=.exe; inspector=$objdump ;;
  *) fail "unsupported TARGET_OS=$target_os (supported: darwin, linux, windows)" ;;
esac
command -v "$inspector" >/dev/null 2>&1 || fail "missing link inspection tool: $inspector"

# Go returns the effective directory after replace. Do not parse JSON with sed.
mod_dir=$(cd "$dir" && go list -mod=readonly -m -f '{{.Dir}}' github.com/GvozdevAD/gopxlib) \
  || fail "cannot resolve github.com/GvozdevAD/gopxlib in $dir (offline)"
[ -n "$mod_dir" ] && [ -f "$mod_dir/go.mod" ] \
  || fail "the selected gopxlib module is not available locally: $mod_dir"
mod_path=$(cd "$mod_dir" && go list -mod=readonly -m -f '{{.Path}}') \
  || fail "cannot read the selected module in $mod_dir"
[ "$mod_path" = github.com/GvozdevAD/gopxlib ] \
  || fail "the selected gopxlib has a different module path: $mod_path"

recipe_version() {
  sed -n 's/^project(gopxlib_dependency VERSION \([0-9][0-9.]*\) .*/\1/p' "$1" | sed -n 1p
}
local_recipe="$repo/build/pxlib/CMakeLists.txt"
recipe_ver=$(recipe_version "$local_recipe")
[ -n "$recipe_ver" ] || fail "cannot find the pxlib version in $local_recipe"
selected="$mod_dir/build/pxlib/CMakeLists.txt"
if [ -f "$selected" ]; then
  sel_ver=$(recipe_version "$selected")
  [ -n "$sel_ver" ] || fail "cannot read the pxlib version in $selected"
  [ "$sel_ver" = "$recipe_ver" ] || fail "pxlib version mismatch: selected gopxlib pins pxlib $sel_ver, local recipe builds pxlib $recipe_ver"
else
  warn "the selected gopxlib has no pxlib recipe; compatibility with pxlib $recipe_ver is unconfirmed"
fi

case "$mode" in
  ""|both) set -- static dynamic ;;
  *) set -- "$mode" ;;
esac
for m; do
  tags=$(app_tags "$m")
  pkg=$(cd "$dir" && go list -mod=readonly -tags "$tags" -f '{{.Name}}' .) \
    || fail "cannot resolve package in DIR ($dir) for $target/$m"
  [ "$pkg" = main ] || fail "DIR must contain a main package for $target/$m (got package $pkg)"
done

# Use a pre-existing, verified archive. The app target has no fetch step.
archive="$repo/.build/pxlib_0.6.10.orig.tar.xz"
[ -f "$archive" ] || fail "missing pxlib 0.6.10 source archive: $archive (no automatic download; obtain it separately and verify SHA-256)"
want_sha=$(sed -n 's/^set(expected "\([0-9a-fA-F]*\)").*/\1/p' "$local_recipe" | sed -n 1p)
[ -n "$want_sha" ] || fail "cannot find the expected pxlib SHA-256 in $local_recipe"
if command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256; }
elif command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum; }
else
  fail "missing SHA-256 tool: shasum or sha256sum"
fi
digest() {
  result=$(sha256) || return 1
  printf '%s\n' "${result%% *}"
}
got_sha=$(digest < "$archive")
[ "$got_sha" = "$want_sha" ] || fail "pxlib archive SHA-256 mismatch: want $want_sha, got $got_sha"
recipe_hash=$(digest < "$local_recipe")
cc_abs=$(command -v "$cc")
case "$cc_abs" in /*) ;; *) cc_abs="$PWD/$cc_abs" ;; esac
cc_hash=$(digest < "$cc_abs")
cc_version=$("$cc_abs" --version)
cmake_version=$(cmake --version)

# Never let make native and make app reconfigure one another's CMake trees.
# Hash important inputs by content, not by freshness relative to CMakeCache.txt.
cache_key() {
  printf '%s\0' v1 "$recipe_ver" "$got_sha" "$recipe_hash" "$target" "$1" \
    "$cc_abs" "$cc_hash" "$cc_version" "$cmake_version" "Unix Makefiles" Release \
    "${CFLAGS-}" "${CPPFLAGS-}" "${LDFLAGS-}" "${SDKROOT-}" "${MACOSX_DEPLOYMENT_TARGET-}" \
    "${CPATH-}" "${C_INCLUDE_PATH-}" "${LIBRARY_PATH-}" "${CMAKE_OSX_ARCHITECTURES-}" \
    "${CMAKE_TOOLCHAIN_FILE-}" "$toolchain_hash" | digest
}
toolchain_hash=
if [ -n "${CMAKE_TOOLCHAIN_FILE-}" ]; then
  [ -f "$CMAKE_TOOLCHAIN_FILE" ] || fail "unavailable CMake toolchain: $CMAKE_TOOLCHAIN_FILE"
  toolchain_hash=$(digest < "$CMAKE_TOOLCHAIN_FILE")
fi

# This marker is written only after a successful CMake build. A truncated
# marker or an incomplete generation cannot be confused with a cache hit.
fingerprint() (
  cd "$1" || exit 1
  for f in CMakeCache.txt include/config.h include/paradox.h include/paradox-gsf.h \
           include/pxversion.h "lib/$lib_out" $import_lib; do
    [ -s "$f" ] || exit 1
    digest < "$f" || exit 1
  done
)

for m; do
  import_lib=
  if [ "$m" = static ]; then
    lib_out=libgopx_static.a
    shared=OFF
  else
    lib_out=$libpx
    shared=ON
    if [ "$target_os" = windows ]; then import_lib=lib/libpx.dll.a; fi
  fi
  key=$(cache_key "$m")
  cache="$repo/.build/app/$target/$m/$key"
  bdir=
  for candidate in "$cache"/build.*; do
    [ -s "$candidate/ready" ] || continue
    actual=$(fingerprint "$candidate") || continue
    [ "$actual" = "$(cat "$candidate/ready")" ] || continue
    bdir=$candidate
    break
  done
  if [ -z "$bdir" ]; then
    mkdir -p "$cache"
    bdir=$(mktemp -d "$cache/build.XXXXXX")
    sysname=
    if [ "$target_os" = windows ]; then sysname=-DCMAKE_SYSTEM_NAME=Windows; fi
    cmake -S "$repo/build/pxlib" -B "$bdir" -G "Unix Makefiles" \
      -DARCHIVE="$archive" -DCMAKE_BUILD_TYPE=Release -DCMAKE_C_COMPILER="$cc_abs" \
      -DBUILD_SHARED_LIBS="$shared" $sysname
    cmake --build "$bdir" --target px
    actual=$(fingerprint "$bdir") || fail "incomplete pxlib build in $bdir"
    printf '%s\n' "$actual" > "$bdir/ready"
  fi

  out="$repo/dist/$target/app/$m"
  bin="$out/app$ext"
  mkdir -p "$out"
  (cd "$dir" && build_go_app "$target_os" "$target_arch" "$m" "$cc_abs" "$bdir" "$bin")
  if [ "$m" = dynamic ]; then
    cp "$bdir/lib/$libpx" "$out/$libpx"
  fi
  OBJDUMP="$objdump" sh "$repo/build/check-link.sh" "$target_os" "$m" "$bin" "$libpx"
  printf 'app: %s OK (%s) -> %s\n' "$m" "$target" "$bin"
done
