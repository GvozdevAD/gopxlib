package gopxlib

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/GvozdevAD/gopxlib/internal/native"
)

// Option customizes how Open reads a table.
type Option func(*openConfig)

// openConfig collects the choices made by Open.
type openConfig struct {
	// encoding selects the code page for text values, e.g. "cp866".
	// Empty means: use the code page from the table header.
	encoding string
	// fieldNameEncoding selects the code page for field names. Empty
	// means: use the value text code page.
	fieldNameEncoding string
	// blobFile is the explicit MB file for external BLOB values.
	// Empty means: try the same-stem ".mb" then ".MB" candidate.
	blobFile string
	// write opens the table for writing instead of read-only.
	write bool
}

// WithEncoding selects the code page for Alpha and Memo values.
// The name is case-insensitive; this release supports CP850, CP866,
// Windows-1251, and Windows-1252 (aliases: "850", "ibm850", "866",
// "ibm866", "1251", "1252", "windows-1251", "windows-1252").
//
// The pages differ in completeness: CP850 and CP866 map every byte
// 0x80-0xFF. Windows-1251 leaves one position unmapped (0x98);
// Windows-1252 leaves five (0x81, 0x8D, 0x8F, 0x90, 0x9D). A byte at an
// unmapped position is an error, not a replacement: Read reports
// ErrUndecodable, and a string containing U+FFFD (the rune those bytes
// would suggest) is rejected by Insert, because none of the supported
// pages can encode it back.
//
// An explicit option wins over the code page stored in the table header.
// An unknown name makes Open fail with ErrUnknownEncoding.
func WithEncoding(name string) Option {
	return func(c *openConfig) { c.encoding = name }
}

// WithFieldNameEncoding selects the code page that decodes field names.
// When set, field names are read with this code page even when the text
// values use a different one (for example names in Windows-1251 and data
// in CP866). It accepts the same names as WithEncoding.
func WithFieldNameEncoding(name string) Option {
	return func(c *openConfig) { c.fieldNameEncoding = name }
}

// WithBlobFile names the MB file that holds external BLOB and Memo
// values. Open resolves relative paths against the working directory.
// A non-empty path selects only that file. An empty path enables automatic
// lookup. The reader replaces the table's last extension with ".mb" and
// tries ".MB" only if the first candidate is missing.
//
// The first external read opens the file. Inline values and NULLs never
// need it. A missing file causes that read to return fs.ErrNotExist.
// Open rejects a path containing a NUL byte with fs.ErrInvalid.
func WithBlobFile(path string) Option {
	return func(c *openConfig) { c.blobFile = path }
}

// WithWrite opens the table for writing instead of read-only. The file
// must exist and be writable: a missing file fails with fs.ErrNotExist,
// a file the OS denies with fs.ErrPermission.
//
// WithWrite accepts only unprotected, unencrypted, non-indexed tables
// with verified field widths and record size. Supported kinds are Alpha,
// Short, Long, AutoInc, Logical, Number, Currency, BCD, Bytes, Date, Time
// and Timestamp. Unsupported layouts and kinds return ErrUnsupported.
// Reading works as usual.
//
// Insert writes records for the supported kinds (BCD fields are rejected
// for any value; see Insert). Update replaces a record in place (a table
// with a BCD field rejects it; see Update), and Delete removes one: a
// delete never re-encodes a stored field, so it is accepted for every kind
// this release takes, BCD included (see their documentation).
func WithWrite() Option {
	return func(c *openConfig) { c.write = true }
}

// Table is an open Paradox table. A Table is safe to share between
// goroutines. Copying a Table value shares the same underlying resources;
// closing it through any copy or reference ends access for all of them.
type Table struct {
	t *native.Table

	// names is the decoded field names in on-disk order, resolved once in
	// Open so that Read does not re-decode or re-check them per record.
	names []string
	// namesCodec decodes names (field names and the table name) with the
	// code page selected for names in Open.
	namesCodec codec
	// data decodes Alpha values and Memo (MemoBLOB) text.
	data codec
	// blob reads external BLOB/Memo values. Shared behind a pointer so a
	// copied Table shares the same MB file.
	blob *blobStore
	// write is set when Open was called with WithWrite.
	write bool
}

// Open opens the Paradox table at path. By default the file is opened
// read-only; WithWrite opens it for writing. The file must exist and
// contain a valid table header. The path must not contain a NUL byte.
// The file must remain unchanged while open. Its size is captured at Open.
//
// Text decoding follows this priority: WithEncoding wins over the code page
// stored in the table header; WithFieldNameEncoding wins over both for
// field names. A header without a usable code page degrades to ASCII:
// Open reports ErrUndecodable for a non-ASCII name. Read reports
// ErrUndecodable for a non-ASCII value.
//
// Open returns an error that satisfies errors.Is for:
//   - fs.ErrInvalid when the path is empty, contains a NUL byte, or an option is nil;
//   - fs.ErrNotExist when the file is missing;
//   - fs.ErrPermission when WithWrite names a file the OS denies for writing;
//   - ErrOpen for a short or inconsistent header, a file rejected by pxlib,
//     or duplicate decoded field names;
//   - ErrUnknownEncoding when an option names an unsupported encoding;
//   - ErrUndecodable when a field name contains a byte the selected code
//     page does not map;
//   - ErrUnsupported when WithWrite finds an unsupported table header,
//     field kind, field width, decimal scale, or record size.
func Open(path string, opts ...Option) (*Table, error) {
	cfg := &openConfig{}
	for i, opt := range opts {
		if opt == nil {
			return nil, fmt.Errorf("open %q: nil option at index %d: %w", path, i, fs.ErrInvalid)
		}
		opt(cfg)
	}

	// Resolve explicit names first so a typo in an option fails before the
	// file is touched.
	if cfg.blobFile != "" && strings.IndexByte(cfg.blobFile, 0) >= 0 {
		return nil, &os.PathError{Op: "open", Path: cfg.blobFile, Err: fs.ErrInvalid}
	}
	var data codec
	if cfg.encoding != "" {
		var err error
		data, err = codecByName(cfg.encoding)
		if err != nil {
			return nil, fmt.Errorf("open %q: %w", path, err)
		}
	}
	nameCodec := data
	if cfg.fieldNameEncoding != "" {
		var err error
		nameCodec, err = codecByName(cfg.fieldNameEncoding)
		if err != nil {
			return nil, fmt.Errorf("open %q: %w", path, err)
		}
	}

	var nt *native.Table
	var err error
	if cfg.write {
		nt, err = native.OpenTableForWrite(path)
	} else {
		nt, err = native.OpenTable(path)
	}
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Table, error) {
		nt.Close()
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	if cfg.encoding == "" {
		page, err := nt.CodePage()
		if err != nil {
			return fail(err)
		}
		data = codecByPage(page)
		if cfg.fieldNameEncoding == "" {
			nameCodec = data
		}
	}

	fields, err := nt.Fields()
	if err != nil {
		return fail(err)
	}
	names := make([]string, len(fields))
	seen := make(map[string]int, len(fields))
	for i, f := range fields {
		name, err := nameCodec.decode(f.Name)
		if err != nil {
			return fail(fmt.Errorf("field %d: %w", i, err))
		}
		if j, dup := seen[name]; dup {
			return fail(fmt.Errorf("%w: fields %d and %d share the name %q after decoding", ErrOpen, j, i, name))
		}
		seen[name] = i
		names[i] = name
	}

	if cfg.write {
		remaining, err := nt.WriteRecordSize()
		if err != nil {
			return fail(err)
		}
		for i, f := range fields {
			if !writableField(f.Kind, f.Size, f.Scale) || f.Size > remaining {
				return fail(fmt.Errorf("field %q has unsupported layout (%s, size %d, scale %d): %w", names[i], f.Kind, f.Size, f.Scale, ErrUnsupported))
			}
			remaining -= f.Size
		}
		if remaining != 0 {
			return fail(fmt.Errorf("field widths do not match record size: %w", ErrUnsupported))
		}
	}

	var blobs *blobStore
	for _, field := range fields {
		if field.Kind == KindMemoBLOB || field.Kind == KindBLOB {
			blobs, err = newBlobStore(cfg.blobFile, path)
			if err != nil {
				return fail(err)
			}
			break
		}
	}
	return &Table{t: nt, names: names, namesCodec: nameCodec, data: data, blob: blobs, write: cfg.write}, nil
}

// Count returns the number of records in the table.
//
// Count returns ErrClosed once the table has been closed.
func (t *Table) Count() (int, error) {
	if t == nil || t.t == nil {
		return 0, ErrClosed
	}
	return t.t.Count()
}

// Read returns a snapshot of the record at index (zero-based, in file
// order). See [Row.Get] for how to distinguish a NULL value from a
// missing field.
//
// Use errors.Is to identify errors returned by Read.
//
//   - ErrOutOfRange means index is negative or at least the record count.
//   - io.ErrUnexpectedEOF means the record or external MB data is truncated.
//   - fs.ErrNotExist means an external value needs a missing MB file.
//   - ErrUnsupported indicates an unsupported field type or MB layout.
//   - ErrUndecodable means a text value contains an unmapped byte.
//   - ErrAlphaNUL means an Alpha value holds a NUL byte followed by data
//     within the field width (embedded by a foreign writer); it is
//     reported instead of being silently truncated.
//   - ErrClosed means the table has been closed.
//
// Any other error carries the reason pxlib recorded for this specific
// failed call, not an earlier failure of the table.
func (t *Table) Read(index int) (Row, error) {
	if t == nil || t.t == nil {
		return Row{}, ErrClosed
	}
	count, err := t.Count()
	if err != nil {
		return Row{}, err
	}
	if index < 0 || index >= count {
		return Row{}, fmt.Errorf("read record %d of %d: %w", index, count, ErrOutOfRange)
	}
	vals, err := t.t.ReadRecord(index)
	if err != nil {
		if field, ok := errors.AsType[*native.FieldDecodeError](err); ok && field.Column >= 0 && field.Column < len(t.names) {
			return Row{}, fmt.Errorf("read record %d: field %q: %w", index, t.names[field.Column], err)
		}
		return Row{}, err
	}
	return t.newRow(index, vals)
}

// Close releases the table's resources, including the MB file if it was
// opened. A second Close returns nil.
//
// Close returns an error when a pending record (see Insert and Update,
// ErrWriteFlush) could not be written to the file at close; that record
// is lost. Use errors.Is to identify ErrCloseFlush.
//
// Operations after Close return ErrClosed.
func (t *Table) Close() error {
	if t == nil || t.t == nil {
		return nil
	}
	if t.blob != nil {
		return errors.Join(t.blob.close(), t.t.Close())
	}
	return t.t.Close()
}
