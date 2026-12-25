# Changelog

All notable changes to gopxlib are documented here.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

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
[0.1.0]: https://github.com/GvozdevAD/gopxlib/releases/tag/v0.1.0