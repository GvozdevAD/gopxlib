package gopxlib

import (
	"fmt"
	"io/fs"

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
}

// WithEncoding selects the code page that decodes Alpha (text) values.
// The name is case-insensitive; this release supports CP850, CP866,
// Windows-1251, and Windows-1252 (aliases: "850", "ibm850", "866",
// "ibm866", "1251", "1252", "windows-1251", "windows-1252").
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

// Table is an open Paradox table. A Table is safe to share between
// goroutines. Copying a Table value shares the same underlying resources;
// closing it through any copy or reference ends access for all of them.
type Table struct {
	t *native.Table

	// names is the decoded field names in on-disk order, resolved once in
	// Open so that Read does not re-decode or re-check them per record.
	names []string
	// data decodes Alpha values.
	data codec
}

// Open opens the Paradox table at path for reading. The file must exist and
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
//   - ErrOpen when pxlib rejects the file or two decoded field names coincide;
//   - ErrUnknownEncoding when an option names an unsupported encoding;
//   - ErrUndecodable when a field name contains a byte the selected code
//     page does not map.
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

	nt, err := native.OpenTable(path)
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

	return &Table{t: nt, names: names, data: data}, nil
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
// order).
//
// Read returns an error that satisfies errors.Is for:
//   - ErrOutOfRange when index is negative or at or past Count;
//   - io.ErrUnexpectedEOF when the record extends past the original file size;
//   - ErrUnsupported when the table contains a field type this release
//     cannot decode yet (only Long and Alpha are supported so far);
//   - ErrUndecodable when a text field contains a byte the selected code
//     page does not map;
//   - ErrClosed once the table has been closed.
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
		return Row{}, err
	}
	return t.newRow(index, vals)
}

// Close releases the table's resources. A second Close returns nil.
//
// Operations after Close return ErrClosed.
func (t *Table) Close() error {
	if t == nil || t.t == nil {
		return nil
	}
	return t.t.Close()
}
