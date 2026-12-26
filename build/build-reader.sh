#!/bin/sh
# Build the independent test reader (build/reader.c) against the bundled
# pxlib 0.6.10 sources in internal/native, without the Go bridge and
# without .build: only the compiler is needed.
#
# Usage: sh build/build-reader.sh <outdir>
#
# The reader binary lands in <outdir>/reader; pass a scratch directory
# (the test suite passes t.TempDir()), not a version-controlled one.
set -eu

if [ $# -ne 1 ]; then
    echo "usage: sh build/build-reader.sh <outdir>" >&2
    exit 2
fi

OUT=$1
SRC=$(cd "$(dirname "$0")/.." && pwd)
CC=${CC:-cc}
mkdir -p "$OUT"

"$CC" -O1 -I "$SRC/internal/native" \
    "$SRC/build/reader.c" \
    "$SRC"/internal/native/pxb_gregor.c \
    "$SRC"/internal/native/pxb_paradox.c \
    "$SRC"/internal/native/pxb_px_crypt.c \
    "$SRC"/internal/native/pxb_px_encode.c \
    "$SRC"/internal/native/pxb_px_error.c \
    "$SRC"/internal/native/pxb_px_head.c \
    "$SRC"/internal/native/pxb_px_io.c \
    "$SRC"/internal/native/pxb_px_memory.c \
    "$SRC"/internal/native/pxb_px_memprof.c \
    "$SRC"/internal/native/pxb_px_misc.c \
    -o "$OUT/reader"
