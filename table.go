package gopxlib

import (
	"fmt"

	"github.com/GvozdevAD/gopxlib/internal/native"
)

// Option customizes how Open reads a table. Later releases add options;
// none are accepted yet.
type Option func(*openConfig)

// openConfig collects the choices made by Open.
type openConfig struct{}

// Table is an open Paradox table. A Table is safe to share between
// goroutines. Copying a Table value shares the same underlying resources;
// closing it through any copy or reference ends access for all of them.
type Table struct {
	t *native.Table
}

// Open opens the Paradox table at path for reading. The file must exist and
// contain a valid table header. The path must not contain a NUL byte.
// The file must remain unchanged while open. Its size is captured at Open.
//
// Open returns an error that satisfies errors.Is for:
//   - fs.ErrInvalid when the path is empty or contains a NUL byte;
//   - fs.ErrNotExist when the file is missing;
//   - ErrOpen when pxlib rejects the file, for example a truncated header.
func Open(path string, opts ...Option) (*Table, error) {
	cfg := &openConfig{}
	for _, opt := range opts {
		opt(cfg)
	}
	t, err := native.OpenTable(path)
	if err != nil {
		return nil, err
	}
	return &Table{t: t}, nil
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
	return newRow(index, vals)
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
