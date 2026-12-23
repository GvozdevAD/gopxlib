package gopxlib

import "github.com/GvozdevAD/gopxlib/internal/native"

var (
	// ErrClosed is returned by operations on a closed table.
	ErrClosed = native.ErrClosed

	// ErrOpen is returned when a table file cannot be opened for reading.
	ErrOpen = native.ErrOpen

	// ErrOutOfRange is returned when a record index is outside the table.
	ErrOutOfRange = native.ErrOutOfRange

	// ErrUnsupported is returned when the table contains a field type this
	// release cannot decode yet.
	ErrUnsupported = native.ErrUnsupported
)
