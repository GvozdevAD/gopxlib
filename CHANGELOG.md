# Changelog

All notable changes to gopxlib are documented here.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.0] - 2026-12-26

### Added

- `Table.Delete(index)` removes one record through pxlib
  `PX_delete_record`: the record disappears, the records after it shift
  one position to the left, and the count is decremented by one. It takes
  no values and re-encodes nothing, so a table with a BCD field can be
  deleted from and the other records keep their stored bytes (unlike
  Insert and Update, which reject a BCD field). An index outside the
  table fails with an error satisfying errors.Is for ErrOutOfRange and
  the file is left byte-for-byte unchanged. Deleting the only record of
  its data block is rejected with an error satisfying errors.Is for
  ErrUnsupported before the file is touched: pxlib 0.6.10 would corrupt
  the block header in that case (addDataSize = -recordsize) and the next
  read or insert of the block would fail. A failed file flush is
  reported with an error satisfying errors.Is for ErrWriteFlush and the
  delete stays pending until Close writes it out (a failed Close reports
  ErrCloseFlush). The delete is not a transaction: a failure in the
  middle of the block repack or the header rewrite leaves the file in a
  mixed state, and the file does not shrink — pxlib keeps the data block
  and a later insert may reuse the freed space.
- `Table.Update(index, changes)` replaces one record in place through
  pxlib `PX_update_record`: the named fields are rewritten and every
  other field of the record, and every other record, keeps its stored
  bytes; the record keeps its position and the count is unchanged. A nil
  value sets NULL (rejected for AutoInc and Bytes, as in Insert), and a
  field without a key keeps its stored value. A table with a BCD field
  rejects every update (pxlib 0.6.10 corrupts the BCD scale on write,
  and an update rewrites every field of the record). A record whose
  AutoInc field is NULL is rejected: pxlib would replace the NULL with a
  generated counter value and advance the header counter. An Alpha field
  of the record that holds a NUL byte with data after it makes the
  update fail with an error satisfying errors.Is for ErrAlphaNUL, because
  pxlib would lose the bytes after the NUL on the way to the file.
  Untouched fields round-trip byte-exactly: Alpha and Bytes are copied
  raw, integers and doubles are re-encoded by pxlib's own put functions
  (a stored zero stays distinct from NULL). A failed file flush is
  reported with an error satisfying errors.Is for ErrWriteFlush and the
  record stays pending until Close writes it out.
- `Table.Insert` writes a real record through pxlib `PX_insert_record`:
  one value per field in on-disk order, `nil` for NULL, and the record
  number pxlib assigned is returned. NULL is rejected for AutoInc and
  Bytes fields because the requested NULL cannot be preserved on re-read;
  BCD fields are rejected for any value because pxlib 0.6.10 stores them
  with a corrupted scale.
- `Table.Rows` ends a running iteration with a single explicit
  `ErrTableModified` error when the table was modified through the same
  `Table` (or a copy of it) while iterating.
- `pxprobe insert <table.db>` interactively appends one record: it lists
  the fields with their accepted input form, prompts for a value per
  field, and performs a single insert. An interrupted or rejected input
  leaves the file unchanged.

### Changed

- Documented in the README (read section) that an Alpha value holding a
  NUL byte with data after it makes Read return an error satisfying
  errors.Is for ErrAlphaNUL, and that Insert rejects such values. No
  behavior change.

- Aligned the package documentation with the actual API: it now covers
  writing (Insert with WithWrite), the encoding and BLOB options,
  Metadata and Row.Get. No behavior change.

- Documented the unmapped positions of the supported code pages: CP850
  and CP866 map every byte, Windows-1251 leaves byte 0x98 unmapped, and
  Windows-1252 leaves bytes 0x81, 0x8D, 0x8F, 0x90, and 0x9D unmapped.
  Such a byte is reported as ErrUndecodable (never replaced), and U+FFFD
  cannot be written with Insert on any supported page. Pinned by a
  regression test. No behavior change.

- Documented the process-wide behavior of an external pxlib build: gopxlib
  calls `PX_boot` on the first `Open` in the process and `PX_shutdown` when
  the last table is closed (pxlib's documented pair). In pxlib 0.6.10
  `PX_shutdown` is empty, so a host using pxlib in parallel is not
  disturbed; an NLS-enabled pxlib may change the process-wide C locale via
  `PX_boot`. No behavior change.

- Documented the insert position: pxlib picks the first free slot it finds
  in file order, so the returned record number, not Count()-1, locates the
  new record, and the records after a reused slot shift by one. Pinned by
  a regression test.
- Documented the Paradox integer encoding: the sign is stored in the top
  bit of the first byte, so the representable range is -32767..32767
  (Short) and -2147483647..2147483647 (Long and AutoInc). The most
  negative int16 and int32 encode an all-zero field (NULL) and are rejected
  by Insert; on read a stored all-zero field is NULL and a stored 0x8000 or
  0x80000000 is the format's encoding of zero, returned as 0. Pinned by
  regression tests.
- Documented the AutoInc insert semantics: an explicit value is stored as
  given without advancing the header auto-increment counter (pxlib
  advances it only on a NULL insert, which gopxlib rejects), the field is
  not enforced unique, and a NULL AutoInc insert by another pxlib-based
  application stores counter+1, which may collide with an explicitly
  stored value. Pinned by a regression test.
- Documented the BCD NULL convention: a BCD field whose first byte is zero
  reads as NULL (pxlib 0.6.10 checks only the first byte), so a stored
  negative zero at scale 0 reads as NULL while the same value at scale > 0
  reads as "-0.000…". Documented on `Row.Get` and in the README. No behavior
  change; the behavior is pinned by `TestAmountsBCDNullMarker` and
  `TestAmountsBCDOddScale`.
- `WithWrite` no longer reports every validated record as
  `ErrUnsupported`; Insert appends and Update replaces records for the
  supported kinds.

- The pxlib 0.6.10 C sources are bundled with the module: a plain
  `go build` compiles and links them, so no Make, CMake, pxlib archive,
  or custom CGO flags are needed. Building still requires cgo and a C
  compiler for the target platform.
- External pxlib remains available with the `px_static` or `px_dynamic`
  build tags against a prepared pxlib; using both tags at once fails the
  build before linking.
- `Table.Metadata` returns a snapshot of the Paradox header: format
  version in tenths, code page, sort order byte, encryption marker, table
  name, raw auto-increment counter, and record and field counts. The
  snapshot stays available after `Close`.
- `pxprobe meta <table.db>` prints the header snapshot, with the file
  format mapped to the Paradox release it denotes.

### Fixed

- `pxprobe insert` no longer discards the result of the final `Close`: a
  failed close (the decisive flush for a record left pending by a failed
  write) is reported with the library's reason instead of a silent
  success, and the command exits non-zero.

- `pxprobe insert` now accepts 1-3 fractional digits in Time and
  Timestamp values ("15:04:05.5" and ".55" in addition to ".500"),
  matching the whole-millisecond values the library accepts, and marks a
  final input line that ends in EOF instead of using it silently.

- Reader calls (`Read`, `Fields`, `Count`) now report the reason pxlib
  recorded for that specific failed call, not the first failure of the
  table's life: after an earlier failure, a later failed call no longer
  reports the stale first reason and its own reason is no longer
  discarded.

- `Read` no longer silently truncates an Alpha value at an embedded NUL
  byte: a NUL that is followed by data within the field width (written by
  a foreign application) is reported with an error satisfying `errors.Is`
  for `ErrAlphaNUL` instead of being read shorter; NUL padding and
  full-width values without a NUL are read exactly as before. The
  read/write asymmetry is now documented on `Row.Get`: gopxlib never
  writes such a value, `Insert` rejects NUL bytes in Alpha.
- `Table.Insert` now returns an error when the inserted record cannot be
  confirmed on disk (file flush or size check fails) instead of reporting
  success; the record stays pending in the table until `Close`.
- `Table.Insert` reports a failed flush or size check with an error that
  satisfies `errors.Is` for `ErrWriteFlush`, distinguishing it from a
  rejected record; the pending record is written out by a successful
  `Close`.
- `Table.Close` now returns an error (identifiable with `errors.Is` as
  `ErrCloseFlush`) when a pending record could not be written to the file
  at close time instead of reporting success; a second `Close` still
  returns `nil`.
- `Table.Insert` no longer reports success when pxlib reports an error
  during the insert (for example, a failed file-header write that
  `PX_insert_record` ignores): the error satisfies `errors.Is` for
  `ErrWriteFlush` and carries pxlib's reason; the record's data may stay
  in pxlib's cache, but the file header is not rewritten at close.

## [0.1.0] - 2026-12-24

### Added

- Read-only access to Paradox tables, including field metadata and record counts.
- Random access with `Table.Read` and lazy iteration with `Table.Rows`.
  Row snapshots remain usable after the table is closed.
- Support for 14 Paradox field types, including BCD values that preserve
  decimal precision and timestamps with millisecond precision.
- Decoding of CP850, CP866, Windows-1251, and Windows-1252 text to UTF-8.
  Field names and values can use different encodings.
- Reading of inline Memo and BLOB values and external values stored in
  companion `.mb` files. Use `WithBlobFile` to specify a custom path.
- Static and dynamic linking with pxlib 0.6.10 via cgo.
- The `pxprobe` command for inspecting tables from the terminal.

[Unreleased]: https://github.com/GvozdevAD/gopxlib/commits/develop/
[0.2.0]: https://github.com/GvozdevAD/gopxlib/releases/tag/v0.2.0
[0.1.0]: https://github.com/GvozdevAD/gopxlib/releases/tag/v0.1.0