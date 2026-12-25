#!/bin/sh
# make app: build an external Go application (DIR) against locally built pxlib.
#
# Product rules:
#   - assembles only: no test data, no application execution;
#   - never modifies the consumer module or creates files inside DIR;
#   - never edits the consumer go.mod/go.sum;
#   - no downloads, no cleanup, no automatic dependency fetching;
#   - failures exit non-zero with a clear reason before any C compilation.
set -eu
export LC_ALL=C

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

# --- Selected gopxlib module --------------------------------------------------
# Resolve the module the consumer actually selected (require/replace), so the
# build never substitutes the user's choice.
mod_json=$(cd "$dir" && go list -mod=readonly -m -json github.com/GvozdevAD/gopxlib 2>&1) \
  || fail "DIR does not use module github.com/GvozdevAD/gopxlib: $dir"

json_first() {
  printf '%s\n' "$mod_json" \
    | sed -n 's/^[[:space:]]*"'"$1"'"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' \
    | sed -n 1p
}
has_replace=$(printf '%s\n' "$mod_json" | sed -n 's/.*"Replace"[[:space:]]*:.*/yes/p' | sed -n 1p)
mod_dir=$(json_first Dir)
mod_ver=$(json_first Version)

local_recipe="$repo/build/pxlib/CMakeLists.txt"
recipe_ver=$(sed -n 's/^project(gopxlib_dependency VERSION \([0-9][0-9.]*\) .*/\1/p' "$local_recipe" | sed -n 1p)
[ -n "$recipe_ver" ] || fail "cannot find the pxlib version in $local_recipe"

if [ "$has_replace" = yes ]; then
  [ -n "$mod_dir" ] && [ -d "$mod_dir" ] \
    || fail "the gopxlib replace points to a missing directory: $mod_dir"
  [ -f "$mod_dir/go.mod" ] \
    || fail "the gopxlib replace is not a module: $mod_dir"
  head -1 "$mod_dir/go.mod" | grep -q '^module github.com/GvozdevAD/gopxlib$' \
    || fail "the gopxlib replace points to a different module: $mod_dir"
  if [ -f "$mod_dir/build/pxlib/CMakeLists.txt" ]; then
    sel_ver=$(sed -n 's/^project(gopxlib_dependency VERSION \([0-9][0-9.]*\) .*/\1/p' "$mod_dir/build/pxlib/CMakeLists.txt" | sed -n 1p)
    if [ -n "$sel_ver" ] && [ "$sel_ver" != "$recipe_ver" ]; then
      fail "pxlib version mismatch: selected gopxlib pins pxlib $sel_ver, local recipe builds pxlib $recipe_ver"
    fi
  else
    warn "the selected local gopxlib copy has no pxlib recipe; compatibility with pxlib $recipe_ver is not confirmed"
  fi
else
  warn "gopxlib $mod_ver is resolved from the module cache (published version); compatibility with the local pxlib $recipe_ver build is not confirmed; a local replace to a gopxlib checkout is the verified combination"
fi

# --- Package in DIR -----------------------------------------------------------
pkg=$(cd "$dir" && go list -mod=readonly -f '{{.Name}}' . 2>/dev/null) \
  || fail "cannot resolve the module in DIR: $dir"
[ -n "$pkg" ] || fail "cannot resolve the module in DIR: $dir"
[ "$pkg" = main ] || fail "DIR must contain a main package (got package $pkg)"

# --- pxlib source archive -----------------------------------------------------
archive="$repo/.build/pxlib_0.6.10.orig.tar.xz"
[ -f "$archive" ] || fail "missing pxlib 0.6.10 source archive: $archive (no automatic download is performed; obtain the archive and verify its SHA-256)"
want_sha=$(sed -n 's/^set(expected "\([0-9a-fA-F]*\)").*/\1/p' "$local_recipe" | sed -n 1p)
[ -n "$want_sha" ] || fail "cannot find the expected pxlib SHA-256 in $local_recipe"
if command -v shasum >/dev/null 2>&1; then
  got_sha=$(shasum -a 256 "$archive" | sed -n 's/^\([0-9a-fA-F]*\).*/\1/p')
elif command -v sha256sum >/dev/null 2>&1; then
  got_sha=$(sha256sum "$archive" | sed -n 's/^\([0-9a-fA-F]*\).*/\1/p')
else
  fail "missing SHA-256 tool: shasum or sha256sum"
fi
[ "$got_sha" = "$want_sha" ] || fail "pxlib archive SHA-256 mismatch: want $want_sha, got $got_sha"

# --- Target -------------------------------------------------------------------
target="$target_os-$target_arch"
ext=
case "$target_os" in
  darwin) libpx=libpx.dylib ;;
  linux) libpx=libpx.so ;;
  windows) libpx=px.dll; ext=.exe ;;
  *) fail "unsupported TARGET_OS=$target_os (supported: darwin, linux, windows)" ;;
esac

if [ "$mode" = "" ] || [ "$mode" = both ]; then
  set -- static dynamic
else
  set -- "$mode"
fi

for m; do
  if [ "$m" = static ]; then
    lib_out=libgopx_static.a
    tags=px_static,px_make
    shared=OFF
  else
    lib_out=$libpx
    tags=px_make
    shared=ON
  fi

  bdir="$repo/.build/$target/$m"
  out="$repo/dist/$target/app/$m"
  bin="$out/app$ext"

  # A build tree from a different C compiler is never reused silently:
  # the cache is retained and the user is told instead.
  cc_abs=$(command -v "$cc" 2>/dev/null || true)
  [ -n "$cc_abs" ] || fail "missing C compiler: $cc"
  if [ -f "$bdir/CMakeCache.txt" ]; then
    cached_cc=$(sed -n 's/^CMAKE_C_COMPILER:[A-Za-z]*=//p' "$bdir/CMakeCache.txt" | sed -n 1p)
    if [ -n "$cached_cc" ]; then
      case "$cached_cc" in
        /*) cached_cc_abs=$cached_cc ;;
        *) cached_cc_abs=$(command -v "$cached_cc" 2>/dev/null || echo "$cached_cc") ;;
      esac
      if [ "$cc_abs" != "$cached_cc_abs" ]; then
        fail "pxlib cache in $bdir was built with C compiler '$cached_cc'; current CC resolves to '$cc_abs'. Build into a fresh build directory; the existing cache is kept"
      fi
    fi
  fi

  cpp=-I"$bdir/include"
  ld=-linkmode=external
  if [ "$m" = dynamic ]; then
    case "$target_os" in
      linux) ld="$ld -extldflags=-Wl,-rpath,\$ORIGIN" ;;
      darwin) ld="$ld -extldflags=-Wl,-rpath,@loader_path" ;;
      windows) cpp="$cpp -DPXLIB_DLL" ;;
    esac
  fi
  sysname=
  if [ "$target_os" = windows ]; then
    sysname=-DCMAKE_SYSTEM_NAME=Windows
  fi

  # Readiness: headers and the mode-specific library must exist, the cache
  # must come from the current compiler, and the pxlib recipe must not be
  # newer than the cache (a changed recipe reconfigures, like CMake itself).
  # An incomplete or partial build tree is never treated as ready and is
  # resumed, not deleted.
  ready=no
  if [ -f "$bdir/CMakeCache.txt" ] && [ -f "$bdir/include/paradox.h" ] \
    && [ -f "$bdir/lib/$lib_out" ]; then
    if [ -f "$repo/build/pxlib/CMakeLists.txt" ] \
      && [ "$repo/build/pxlib/CMakeLists.txt" -nt "$bdir/CMakeCache.txt" ]; then
      ready=no
    else
      ready=yes
    fi
  fi
  if [ "$ready" = no ]; then
    cmake -S "$repo/build/pxlib" -B "$bdir" -G "Unix Makefiles" \
      -DARCHIVE="$archive" -DCMAKE_BUILD_TYPE=Release -DCMAKE_C_COMPILER="$cc" \
      -DBUILD_SHARED_LIBS="$shared" $sysname
    cmake --build "$bdir" --target px
  fi
  [ -f "$bdir/include/paradox.h" ] && [ -f "$bdir/lib/$lib_out" ] \
    || fail "pxlib for $target/$m did not finish building in $bdir"

  mkdir -p "$out"
  ( cd "$dir" && env CGO_ENABLED=1 GOOS="$target_os" GOARCH="$target_arch" CC="$cc" \
      CGO_CPPFLAGS="$cpp" CGO_LDFLAGS="-L$bdir/lib" \
      go build -mod=readonly -trimpath -tags "$tags" -ldflags "$ld" -o "$bin" . )

  if [ "$m" = dynamic ]; then
    cp "$bdir/lib/$libpx" "$out/$libpx"
  fi

  OBJDUMP="$objdump" sh "$repo/build/check-link.sh" "$target_os" "$m" "$bin" "$libpx"
  printf 'app: %s OK (%s) -> %s\n' "$m" "$target" "$bin"
done
