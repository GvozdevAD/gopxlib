# genpxlib

`genpxlib` regenerates the copy of pxlib 0.6.10 bundled with gopxlib.
Ordinary builds use the files in [`internal/native/`](../../native/)
directly. You only need this tool to update or verify those files.

## Regenerate the sources

You'll need Go, `xz`, and `tar` on your `PATH`. Place the original
[pxlib archive](https://deb.debian.org/debian/pool/main/p/pxlib/pxlib_0.6.10.orig.tar.xz)
in `.build/`, then run this command from the repository root.

```sh
go run ./internal/cmd/genpxlib .build/pxlib_0.6.10.orig.tar.xz .build/pxlib-review
```

The last argument is the output directory. Choose a fresh directory for
each run. The generator refuses to overwrite existing files.

Before writing any files, the generator checks the archive against this
SHA-256 digest.

```text
01e71e59c1aef9811af9fb7828b69108671671f801cd1fe392d75ea1aadfb355
```

## Review the output

The bundled code consists of 10 C files and 15 headers. The generator
prints a manifest to standard output with SHA-256 digests for the original
and generated files. Running it twice on the same archive should produce
byte-for-byte identical files.

Compare the output with the `pxb_` files in `internal/native/` before
updating the bundled copy. To make a change that survives regeneration,
update the generator and run it again.

## How the bundled copy differs from upstream

- **File names and includes.** The generator prefixes file names with
  `pxb_` and rewrites local `#include` directives to match. This keeps
  bundled headers separate from headers supplied by an external pxlib.
- **Build tags.** Each C file starts with
  `//go:build cgo && !px_static && !px_dynamic && !px_make` so Go compiles
  it only in bundled mode.
- **Windows headers.** In `pxb_paradox.c`, the generator uses `windows.h`
  and `winbase.h` so MinGW can find them on case-sensitive file systems.
- **Configuration.** The generator fills in three public header templates
  and `pxb_config.h` for pxlib 0.6.10 with iconv, recode, and GSF disabled.
  The target compiler determines byte order. On little-endian targets,
  `WORDS_BIGENDIAN` stays undefined.

Generation fails if a template variable remains unresolved or a local
include still uses an upstream file name.

## License and credits

The bundled files retain the upstream copyright and permission notices.
[`pxb_COPYING`](../../native/pxb_COPYING) contains the GPL version 2 text
from the pxlib archive. `paradox.c` carries its own LGPL notice.

See [`NOTICE`](../../../NOTICE) for third-party credits and license details.
