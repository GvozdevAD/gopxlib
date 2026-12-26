# gopxlib

Read Paradox `.db` files from Go. gopxlib uses [pxlib](https://pxlib.sourceforge.net/)
0.6.10 through cgo and opens tables read-only by default. The development
branch also supports writing records (see [Writing](#writing)).

| Paradox field | Go value |
| --- | --- |
| Alpha | UTF-8 `string` |
| Short | `int16` |
| Long | `int32` |
| AutoInc | `int32` |
| Logical | `bool` |
| Number | `float64` |
| Currency | `float64` |
| BCD | `string` with exactly `Field.Scale` fractional digits |
| Bytes | `[]byte` of length `Field.Size` |
| Memo | UTF-8 `string` via the data encoding |
| BLOB | `[]byte` of the stored value |
| Date | `time.Time` at midnight UTC |
| Time | `time.Duration` (milliseconds since midnight) |
| Timestamp | `time.Time` with millisecond precision, UTC |

Graphic, OLE, and formatted memo fields are reported by `Fields()` but
return `ErrUnsupported` when a record read reaches them.

## Memo and BLOB

Memo values use the same code page as Alpha. The reader decodes the
declared length, preserving trailing spaces, CRLF and embedded NUL bytes.
An unmapped byte returns `ErrUndecodable`. Each `Get` call returns an
independent `[]byte` for a BLOB. A zero-length descriptor represents NULL
for both types. `Field.Size` gives the field width in the DB record.

Inline values and NULLs need no companion file. For an external value,
the reader opens the table's `.mb` file, trying `.MB` only if `.mb` is missing.
The suffix replaces the last extension or is appended to an extensionless
path. A non-empty `WithBlobFile` path selects only that file. `Open` resolves
relative paths and rejects an explicit path containing NUL with `fs.ErrInvalid`.

A missing file returns `fs.ErrNotExist` on the first read that needs it.
Truncated values return `io.ErrUnexpectedEOF`. The reader supports
unencrypted tables with the 4 KiB MB layout used by pxlib 0.6.10,
including type 2 groups and type 3 blocks with 64 slots. Keep both files
unchanged while the table is open.

```go
tbl, err := gopxlib.Open("Snapshot.2026.db", gopxlib.WithBlobFile("related-data.mb"))
if err != nil {
	return err
}
defer tbl.Close()
```

The `.mb` file is opened lazily, shared by a copied `Table`, and closed by
`Close`. A `Row` snapshot stays usable after the table is closed.

## Writing

`WithWrite` opens the table for writing and enables the write interface.
`Insert` appends a record, `Update` replaces one in place, and `Delete`
removes one. Insert and Update reject a BCD field for any value because
pxlib 0.6.10 stores a corrupted scale; Delete is accepted for BCD tables
because it shifts the raw stored bytes and re-encodes nothing. NULL is
rejected for AutoInc and Bytes fields on Insert and Update because it
cannot be preserved on re-read.
An explicit AutoInc value is stored as given without advancing the header
auto-increment counter (pxlib advances it only on a NULL insert, which is
rejected), and it is not checked for uniqueness: it may duplicate an
already stored value, and a NULL AutoInc insert by another pxlib-based
application stores counter+1, which may collide with it.

- A table opened without `WithWrite` returns `ErrReadOnly` from all
  three operations.
- `WithWrite` accepts only unprotected, unencrypted, non-indexed DB tables
  (file type 2, no primary key) with the verified field set
  (Alpha, Short, Long, AutoInc, Logical, Number, Currency, BCD, Bytes,
  Date, Time, Timestamp). Index files and tables with BLOB, Memo or
  unknown fields fail `Open` with `ErrUnsupported`. A file the OS denies
  for writing fails with `fs.ErrPermission`. Unsupported widths, scales
  and record sizes fail with `ErrUnsupported`. After `Close`, all three
  methods return `ErrClosed`, including on read-only copies.
- `Insert(values...)` takes exactly one value per field in on-disk order;
  `nil` means NULL. Omitting or adding values is an error — there are no
  hidden defaults. The returned record number locates the new record:
  pxlib reuses the first free slot it finds in file order, so it is not
  necessarily the previous `Count()-1`, and the records after a reused
  slot shift by one.
- `Update(index, changes)` takes only the changed fields; `nil` sets NULL
  and a field without a key keeps its stored bytes. Unknown names and an
  empty change set are errors. The record keeps its position and the
  record count is unchanged; untouched fields and records keep their
  stored bytes (Alpha padding included). A table with a BCD field
  rejects every update with `ErrUnsupported`, as does a record whose
  AutoInc field is NULL (pxlib would replace it with a generated counter
  value and advance the header counter). An Alpha field of the record
  that holds a NUL byte with data after it (a foreign writer) makes the
  update fail with an error satisfying `errors.Is` for `ErrAlphaNUL`,
  because pxlib would lose the bytes after the NUL. A failed file flush
  is reported with `ErrWriteFlush` and the record stays pending until
  `Close`.
- `Delete(index)` removes the record at `index`: the record disappears,
  the records after it shift one position to the left, and the count is
  decremented by one. It takes no values and rewrites no field, so a BCD
  table can be deleted from and the other records keep their stored
  bytes. Deleting the only record of its data block is rejected with
  `ErrUnsupported` before the file is touched: pxlib 0.6.10 corrupts the
  block header in that case (addDataSize = -recordsize) and the next read
  or insert of the block would fail. An index outside the table
  (including any index on an empty table) fails with `ErrOutOfRange` and
  the file is unchanged. A failed file flush is reported with
  `ErrWriteFlush` and the delete stays pending until `Close`. The delete
  is not a transaction: a failure in the middle of the block repack or
  the header rewrite leaves the file in a mixed state, and the file does
  not shrink (pxlib keeps the data block; a later insert may reuse the
  freed space).

Values are strictly typed to the field kind, the same types `Row.Get`
returns. The values -32768 (Short) and -2147483648 (Long and AutoInc)
encode NULL and fail validation: the Paradox integer format stores the sign
in the top bit of the first byte, so those values are not representable
(range: -32767..32767 for Short, -2147483647..2147483647 for Long and
AutoInc). On read, a stored all-zero field is NULL and a stored 0x8000 or
0x80000000 is the format's encoding of zero, returned as 0 (not NULL and
not a minimal negative integer). Alpha rejects empty strings and embedded
NUL bytes. Its width is checked after encoding with the data codec.
A rune the code page cannot map fails with `ErrUndecodable`. BCD strings
must be plain decimals with exactly `Field.Scale` fractional digits and
at most 32 stored digits. At scale 32 the leading zero before the point
is implicit. At scale 0 omit the point. Numbers must be finite. Date
and Timestamp require `time.UTC` and years 1 through 9999. Date requires
midnight and Timestamp requires whole milliseconds. Time must be whole
milliseconds from midnight. Bytes fields require exactly `Field.Size` bytes.
Failures wrap
`ErrInvalidValue` (or `ErrUndecodable`).

## Quick start

Use the Go version in [go.mod](go.mod), a C compiler, GNU Make, CMake 3.21
or later, and curl. The build uses a POSIX shell. Link checks use `readelf`
on Linux and `otool` on macOS.

Run these commands from the repository root.

```sh
make check
go run ./cmd/pxprobe testdata/people.db
```

The probe prints the field and record counts, then each record as a
vertical list of field names and values. The probe quotes text containing
control characters, surrounding whitespace, an initial double quote, the
empty string, or the literal `NULL`. An unquoted `NULL` denotes a null field.

`go run ./cmd/pxprobe insert table.db` interactively appends one record:
it lists the fields with their accepted input form, prompts for a value per
field in on-disk order (empty line = NULL), and inserts with a single
call. Ctrl-D, a bad value, or a rejected field aborts without touching
the file, and the rejected insert prints the field name and reason.
BCD fields are rejected in this release (pxlib 0.6.10 scale defect), and
NULL is rejected for AutoInc and Bytes fields.

On the first run, `make check` downloads pxlib, verifies its checksum, and
prepares the C headers and libraries. It runs a smoke test, `go vet`, and the
Go tests with both static and dynamic linking. Once the dependencies are
built, you can also run `go test ./...` directly.

## Iterate over rows

Save this program as `cmd/readnames/main.go` inside the checkout. The
subdirectory keeps the executable separate from the `gopxlib` package.

```go
package main

import (
	"fmt"
	"log"

	"github.com/GvozdevAD/gopxlib"
)

func main() {
	if err := printNames("testdata/people.db"); err != nil {
		log.Fatal(err)
	}
}

func printNames(path string) error {
	tbl, err := gopxlib.Open(path)
	if err != nil {
		return err
	}
	defer tbl.Close()

	for row, err := range tbl.Rows() {
		if err != nil {
			return err
		}
		name, ok := row.Get("NAME")
		if !ok {
			return fmt.Errorf("missing NAME field")
		}
		fmt.Println(name)
	}
	return nil
}
```

Run `go run ./cmd/readnames` from the repository root to print the three names.

```text
Ada
Boris
Clara
```

`Rows()` reads one record at a time. Each pass starts at the first record.
Breaking out of the loop stops reading. A read error ends the iteration.

## Read one record

For an open table `tbl`, `Read(0)` returns a snapshot of the first record.
The snapshot stays usable after the table is closed.

```go
row, err := tbl.Read(0)
if err != nil {
	return err
}
id, _ := row.Get("ID")
name, ok := row.Get("NAME")
fmt.Println(id, name, ok)
```

The sample prints `13 Ada true`. The second return value of `Get` tells you
whether the field exists.

| Field state | Result of `row.Get(name)` |
| --- | --- |
| Present with a value | `(value, true)` |
| Present and NULL | `(nil, true)` |
| Unknown name | `(nil, false)` |

An Alpha value written by a foreign tool may hold a NUL byte with data
after it; such a value cannot be returned without losing data. `Read`
reports it with an error satisfying `errors.Is` for `ErrAlphaNUL` (and
`Rows` ends the iteration with that error). `Row.Get` itself does not
return an error for this case: the field is absent from the row. gopxlib
never writes such a value; `Insert` rejects NUL bytes in Alpha.

Numeric zero and logical `false` are values. For example, a Logical field
containing `false` returns `(false, true)`, while a NULL field returns
`(nil, true)`. An AutoInc field returns the value stored in the record.

Currency preserves the stored double. Some decimal amounts cannot be
represented exactly as `float64`. BCD preserves decimal digits and trailing
zeros. For example, zero at scale 4 is `"0.0000"`, and 42 at scale 0 is
`"42"`. A BCD field whose first byte is zero reads as NULL (pxlib 0.6.10
checks only the first byte); a stored negative zero at scale 0 therefore
reads as NULL, while the same value at scale > 0 reads as `"-0.000…"`.

For Bytes, each call to `Get` returns an independent copy of the entire
fixed-width field, including leading and trailing zeros. An all-zero field
returns a slice of zeros. The reader cannot distinguish that byte pattern
from a binary NULL stored in the same form.

Date and Timestamp preserve the calendar values from the file in UTC,
independent of the system time zone. Supported years range from 0001 to
9999. Date uses midnight. Timestamp has millisecond precision. Time is a
duration since midnight with no time zone. Its `Milliseconds()` value
ranges from 0 to 86,399,999.

Midnight (`time.Duration(0)`) and the first day (`time.Time{}`) are values.
A NULL field returns `(nil, true)`. Invalid temporal values, including
fractional milliseconds, cause a read error and stop iteration.

## Inspect the schema

`Fields()` returns the columns in file order.

```go
fields, err := tbl.Fields()
if err != nil {
	return err
}
for _, f := range fields {
	fmt.Println(f.Name, f.Kind, f.Size)
}
```

## Table metadata

`Metadata()` returns a snapshot of the Paradox header without reading
records. It reports the format in tenths (`FormatVersion`, 70 is Paradox
7.0), the header `CodePage` independent of `WithEncoding`, the header
`SortOrder` byte (0-255), a nonzero encryption marker (`Encrypted`), the
raw `AutoIncCounter` (it does not predict the next identifier and is not
advanced by `Insert` in this table; see Writing), the table
name from the header, and the record and field counts. The snapshot stays
available after `Close`.

```go
meta, err := tbl.Metadata()
if err != nil {
	return err
}
fmt.Println(meta.FormatVersion, meta.CodePage, meta.TableName,
	meta.NumRecords, meta.NumFields, meta.AutoIncCounter, meta.Encrypted)
```

## Text encoding

gopxlib supports CP850, CP866, Windows-1251, and Windows-1252.
By default, the table header determines the encoding for Alpha values and
field names. `WithEncoding` overrides both. `WithFieldNameEncoding` selects
a different encoding for field names only.

In `testdata/mixed.db`, the field name is in Windows-1251 and its value is
in CP866. Open the table once with both options.

```go
tbl, err := gopxlib.Open("testdata/mixed.db",
	gopxlib.WithEncoding("cp866"),
	gopxlib.WithFieldNameEncoding("windows-1251"),
)
if err != nil {
	return err
}
defer tbl.Close()

row, err := tbl.Read(0)
if err != nil {
	return err
}
value, ok := row.Get("ТЕМА")
fmt.Println(value, ok) // Привет true
```

An unsupported encoding name returns `ErrUnknownEncoding`. If the header
code page is unknown, only ASCII is accepted unless you supply an encoding.
An unmapped byte in a field name makes `Open` return `ErrUndecodable`.
An unmapped byte in a value makes `Read` return the same error.
The pages differ in completeness: CP850 and CP866 map every byte, while
Windows-1251 leaves byte 0x98 and Windows-1252 leaves bytes 0x81, 0x8D,
0x8F, 0x90, and 0x9D unmapped. Such a byte makes `Open`/`Read` return
`ErrUndecodable` (an error, never a replacement), and the suggested
replacement rune U+FFFD cannot be written with `Insert` on any supported
page. Use `errors.Is` to check wrapped errors.

## Use gopxlib in another Go module

The Go module uses cgo. By default pxlib 0.6.10 is **bundled**: its C
sources are part of the module (`internal/native/pxb_*`) and compiled by
cgo. You only need the Go version from `go.mod`, cgo enabled, and a C
compiler for your target. There is no pxlib to install, no Make, CMake,
`go generate`, build tag, or `CGO_*FLAGS` to set:

```sh
go build .
```

The resulting application does not need a separate pxlib library; system
libraries of the target OS are fine.

Three link modes exist. Bundled is the default; the external modes link a
pxlib you prepared yourself and are the escape hatch for custom pxlib
builds:

| Mode | Build tags | pxlib source |
| --- | --- | --- |
| Bundled (default) | none | the `internal/native/pxb_*` sources in the module |
| External static | `px_static` (or `px_static,px_make`) | a prepared static archive and public headers |
| External dynamic | `px_dynamic` or `px_make` | a prepared shared library and public headers |

`px_static` and `px_dynamic` are mutually exclusive; setting both fails the
build with a clear configuration error before linking. The `px_make` tag
means "the include and library paths come from the environment" (Make or
`CGO_*FLAGS`) instead of the development fallbacks in a gopxlib checkout.

With an external pxlib the library code runs inside your process: gopxlib
calls `PX_boot` on the first `Open` in the process and `PX_shutdown` when
the last table is closed — pxlib's documented boot/shutdown pair. In pxlib
0.6.10 `PX_shutdown` is an empty function, so closing your last gopxlib
table does not disturb pxlib documents the host application opens in
parallel. If your pxlib was built with NLS enabled (typical for
distribution builds), `PX_boot` additionally calls `setlocale(LC_ALL, "")`
on first use — a process-wide C locale change shared with the host
application. The bundled pxlib is built without NLS and has no such effect.

### External pxlib (prepared library)

You need the pxlib public headers and library for your target. The commands
below build them on Linux or macOS using a checkout of the same gopxlib
revision as your application.

Run the commands from your application's module directory after importing
`github.com/GvozdevAD/gopxlib` in your code. Set `repo` to an absolute path
without spaces. Use the same shell for all steps.

```sh
repo=/path/to/gopxlib
target="$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
```

For a local development checkout, point the Go module at that checkout.
Skip this step if your `go.mod` already requires the published version
you intend to build.

```sh
go mod edit "-replace=github.com/GvozdevAD/gopxlib=$repo"
go mod tidy
```

To link pxlib statically into your application, run

```sh
make -C "$repo" MODE=static native
b="$repo/.build/$target/static"
CGO_ENABLED=1 CGO_CPPFLAGS="-I$b/include" CGO_LDFLAGS="-L$b/lib" \
  go build -tags=px_static,px_make -ldflags=-linkmode=external -o app .
```

For dynamic linking, build the shared library and copy it next to `app`.
The loader path below lets the executable find it after both files move.

```sh
make -C "$repo" MODE=dynamic native
b="$repo/.build/$target/dynamic"
case "$(go env GOHOSTOS)" in
  linux)  lib=libpx.so;    origin='$ORIGIN' ;;
  darwin) lib=libpx.dylib; origin='@loader_path' ;;
esac
CGO_ENABLED=1 CGO_CPPFLAGS="-I$b/include" CGO_LDFLAGS="-L$b/lib" \
  go build -tags=px_make \
    -ldflags="-linkmode=external -extldflags=-Wl,-rpath,$origin" -o app .
cp "$b/lib/$lib" .
```

### Updating the bundled pxlib

The bundled sources are generated, not hand-edited. To regenerate them from
the pinned release archive, library maintainers run

```sh
go run ./internal/cmd/genpxlib .build/pxlib_0.6.10.orig.tar.xz <fresh-dir>
```

The tool verifies the archive SHA-256 before writing, applies the
transformations documented in `internal/cmd/genpxlib/README.md`, and refuses
to overwrite existing files. The original notices and the pxlib license
text are preserved (`internal/native/pxb_COPYING`, `NOTICE`).

The [consumer](consumer/) module demonstrates the public API.

## Build your application from the gopxlib checkout (`make app`)

If your module already depends on `github.com/GvozdevAD/gopxlib`, you can
build it from the gopxlib repository root in one command. `DIR` is the
absolute path of your module root (a `go.mod` with `package main` in the
current directory of that module; spaces in the path are supported).

```sh
make app DIR="/absolute/path/to/application"      # static and dynamic
make app DIR="/absolute/path/to/application" MODE=static
make app DIR="/absolute/path/to/application" MODE=dynamic
```

Outputs, relative to the checkout:

| Mode | Files |
| --- | --- |
| static | `dist/<os>-<arch>/app/static/app` |
| dynamic | `dist/<os>-<arch>/app/dynamic/app` and the matching `libpx.so`, `libpx.dylib`, or `px.dll` next to it |

On Windows the executable is `app.exe`. Static linking applies to pxlib only;
the executable may still depend on system libraries. The shared library is
placed next to the executable with a relative loader path (`$ORIGIN` on Linux,
`@loader_path` on macOS), so both files stay linked when moved together.

Requirements on the build machine: the Go version from `go.mod`, cgo with a
C compiler, GNU Make, CMake 3.21 or later, and `readelf` (Linux) or `otool`
(macOS) for the link check. Windows cross-builds need the MinGW-w64 compiler
and its objdump. Checksum verification uses shasum or sha256sum. The Go
toolchain and required Go modules must already be available locally.
The app command uses GOWORK=off and resolves the module in DIR independently
of a surrounding workspace. It disables automatic Go toolchain switching
and module fetching.

The command builds only: it does not run your application, does not copy test
data, and does not create or modify files inside `DIR`, including `go.mod`
and `go.sum`. Your module keeps the gopxlib version it selected:

- The effective module directory comes from `go list -m`, including any
  local `replace`. A pxlib version mismatch in its build recipe fails the
  build. A missing recipe generates a warning.
- Packages are checked with the selected GOOS, GOARCH and build tags.

The pxlib sources come from the pre-existing local archive
`.build/pxlib_0.6.10.orig.tar.xz`. Its SHA-256 must match the pin in
`build/pxlib/CMakeLists.txt`. If the archive is missing, the command
reports the expected path. The app cache under `.build/app/` is separate
from the ordinary Make builds. Its keys include the target, link mode,
archive and recipe hashes, compiler identity and flags. Only completed
builds with matching header and library checksums can be reused. A new
configuration or an incomplete entry gets a separate directory.
A warm run still builds your Go application and can reuse pxlib without
compiling its C sources again.

Bundling the pxlib C sources inside the Go module is discussed separately;
this command always links a locally built pxlib.

## Build the sample CLI

Run these targets from the gopxlib repository root.

| Command | Output |
| --- | --- |
| `make static` | `pxprobe` with pxlib linked into the executable |
| `make dynamic` | `pxprobe` and the matching pxlib shared library |

Builds go to `dist/<os>-<arch>/<mode>/`. For a dynamic build, keep the shared
library alongside the executable. Static linking here applies to pxlib.
The executable may still depend on system libraries.

`make check-consumer` additionally builds and runs the external `consumer/`
module in both modes, outside the repository, and verifies the resulting
links with `otool`/`readelf`. Use `make check-app` to exercise `make app`
with a copy of the bundled consumer on Linux or macOS. This check keeps
its build files and binaries in a private temporary directory and prints
the path so you can inspect the result.

## Compatibility

- Read-only access to unencrypted Paradox tables, as supported by pxlib 0.6.10.
- Writing: `Insert` appends, `Update` replaces, and `Delete` removes
  records for the supported kinds. BCD fields are rejected for any
  Insert and Update value (pxlib 0.6.10 corrupts the BCD scale on
  write); Delete is accepted for BCD tables because it re-encodes
  nothing. NULL is rejected for AutoInc and Bytes fields, and a record
  with a NULL AutoInc field cannot be updated.
- Field types: see the table at the top of this file. Graphic, OLE, and
  formatted memo fields are reported by `Fields()` but return
  `ErrUnsupported` on read.
- Memo/BLOB: unencrypted tables with the 4 KiB MB layout of pxlib 0.6.10.
- Encodings: CP850, CP866, Windows-1251, Windows-1252, plus ASCII fallback.
- Header metadata: `Metadata()` exposes the fields above; the author,
  file update time, and block-size fields of the header are not exposed.
- The checked-in DB samples use the Paradox 7 file layout
  (`fileVersionID = 12`, `fileType = 2`). Compatibility with Paradox 5,
  indexed tables (type 0), and other layouts still needs independent samples.
- Platform verification requires running the built binaries on that platform.

## License

gopxlib is free software under the GNU General Public License, version 2
or (at your option) any later version. See `LICENSE` and `NOTICE`.

The build downloads and links pxlib 0.6.10. See `NOTICE` for the license
terms that apply to pxlib.
