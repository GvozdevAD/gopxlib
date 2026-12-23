#!/bin/sh
set -eu
export LC_ALL=C
os=$1 mode=$2 bin=$3 lib=$4
case "$os" in
  linux)
    raw=$(readelf -d "$bin")
    if printf '%s\n' "$raw" | grep -Eq '\((RPATH|RUNPATH)\).*[/]\.build/'; then
      echo "unexpected build directory in library search path: $bin" >&2
      exit 1
    fi
    deps=$(echo "$raw" | awk '/NEEDED/{gsub(/[][]/,"",$NF);print $NF}') ;;
  darwin)  raw=$(otool -L "$bin"); deps=$(echo "$raw" | awk 'NR>1{print $1}') ;;
  windows) raw=$("$OBJDUMP" -p "$bin"); deps=$(echo "$raw" | awk '/DLL Name:/{print $3}') ;;
  *) exit 2 ;;
esac
printf '%s\n' "$deps"
actual=static
if printf '%s\n' "$deps" | grep -Eiq '(^|/)(lib)?px(lib)?([.][0-9]+)*[.](so([.][0-9]+)*|dll|dylib)$'; then
  actual=dynamic
fi
if [ "$actual" != "$mode" ]; then
  echo "pxlib: want $mode, found $actual in $bin" >&2
  exit 1
fi
if [ "$mode" = dynamic ]; then
  test -s "$(dirname "$bin")/$lib"
  printf '%s\n' "$deps" | awk -F/ '{print $NF}' | grep -Fxiq "$lib"
fi
echo "pxlib: $mode OK ($os)"
