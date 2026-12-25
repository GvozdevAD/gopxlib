package gopxlib

import "fmt"

// Metadata is a snapshot of the Paradox table header. It is owned by the
// caller and stays available after the table is closed.
type Metadata struct {
	// FormatVersion is the file format in tenths: 70 is Paradox 7.0,
	// 35 is 3.5. It does not identify the application that wrote the file.
	FormatVersion int
	// CodePage is the code page stored in the header, independent of
	// WithEncoding.
	CodePage int
	// SortOrder is the header sort order byte, 0-255.
	SortOrder int
	// Encrypted reports a nonzero header encryption marker.
	Encrypted bool
	// TableName is the table name from the header, decoded with the name
	// code page; empty when the header has no name.
	TableName string
	// AutoIncCounter is the raw header counter; it does not predict the
	// next identifier. Insert through this table never advances it: an
	// explicit AutoInc value is stored as given and a NULL insert is
	// rejected. A NULL AutoInc insert by another pxlib-based application
	// advances it, and the generated value may collide with an explicitly
	// stored one.
	AutoIncCounter int32
	// NumRecords and NumFields match Count and len(Fields) for an
	// unmodified table.
	NumRecords int
	NumFields  int
}

// Metadata returns a snapshot of the table header.
//
// Metadata returns ErrClosed once the table has been closed, also when it
// was closed through a copy.
//
// The table name is decoded with the same code page priority as field
// names; a byte the code page does not map returns an error wrapping
// ErrUndecodable.
func (t *Table) Metadata() (Metadata, error) {
	if t == nil || t.t == nil {
		return Metadata{}, ErrClosed
	}
	h, err := t.t.HeaderMeta()
	if err != nil {
		return Metadata{}, err
	}
	name, err := t.namesCodec.decode(h.TableName)
	if err != nil {
		return Metadata{}, fmt.Errorf("decode table name: %w", err)
	}
	return Metadata{
		FormatVersion:  h.FormatVersion,
		CodePage:       h.CodePage,
		SortOrder:      h.SortOrder,
		Encrypted:      h.Encrypted,
		TableName:      name,
		AutoIncCounter: int32(h.AutoInc),
		NumRecords:     h.NumRecords,
		NumFields:      h.NumFields,
	}, nil
}
