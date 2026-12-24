# gopxlib

Read Paradox `.db` files from Go. gopxlib uses [pxlib](https://pxlib.sourceforge.net/)
0.6.10 through cgo and opens tables read-only.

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
| Date | `time.Time` at midnight UTC |
| Time | `time.Duration` (milliseconds since midnight) |
| Timestamp | `time.Time` with millisecond precision, UTC |

`Fields()` also reports other field types. Reading a record that contains an
unsupported type returns `ErrUnsupported`.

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
vertical list of field names and values.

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

Numeric zero and logical `false` are values. For example, a Logical field
containing `false` returns `(false, true)`, while a NULL field returns
`(nil, true)`. An AutoInc field returns the value stored in the record.

Currency preserves the stored double. Some decimal amounts cannot be
represented exactly as `float64`. BCD preserves decimal digits and trailing
zeros. For example, zero at scale 4 is `"0.0000"`, and 42 at scale 0 is
`"42"`.

For Bytes, each call to `Get` returns an independent copy of the entire
fixed-width field, including leading and trailing zeros. An all-zero field
returns a slice of zeros. The reader cannot distinguish that byte pattern
from a binary NULL stored in the same form.

Date, Time, and Timestamp are decoded to UTC and are not converted to the
local timezone. A Date is the calendar day at midnight UTC. A Time is the
millisecond offset from midnight as a `time.Duration` (0 to 86_399_999). A
Timestamp is a `time.Time` with millisecond precision. Midnight
(`time.Duration(0)`) and the first day (`time.Time{}`) are values, not NULL;
a NULL field still returns `(nil, true)`. Out-of-range or fractional values
are a read error (not `ErrUnsupported`) and stop a `Rows()` iteration.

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
Use `errors.Is` to check wrapped errors.

## Use a local checkout in another Go module

Downloading the Go module alone leaves the native dependency unbuilt.
For local development, place your application next to the `gopxlib`
checkout and run `make check` in that checkout.

Import `github.com/GvozdevAD/gopxlib` in your application and update
the database path for its working directory. Run these commands from
the application directory containing its own `go.mod`.

```sh
go mod edit -replace=github.com/GvozdevAD/gopxlib=../gopxlib
go mod tidy
go build -tags=px_static .
```

The local `replace` directive points Go to the checkout where pxlib was
built. The `px_static` tag links pxlib into the executable. To use the local
shared library during development, run `go build .` without the tag.

## Build the sample CLI

Run these targets from the gopxlib repository root.

| Command | Output |
| --- | --- |
| `make static` | `pxprobe` with pxlib linked into the executable |
| `make dynamic` | `pxprobe` and the matching pxlib shared library |

Builds go to `dist/<os>-<arch>/<mode>/`. For a dynamic build, keep the shared
library alongside the executable. Static linking here applies to pxlib.
The executable may still depend on system libraries.

## License

gopxlib is free software under the GNU General Public License, version 2
or (at your option) any later version. See `LICENSE` and `NOTICE`.

The build downloads and links pxlib 0.6.10. See `NOTICE` for the license
terms that apply to pxlib.
