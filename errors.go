package gopxlib

import (
	"errors"

	"github.com/GvozdevAD/gopxlib/internal/native"
)

var (
	// ErrClosed is returned by operations on a closed table.
	ErrClosed = native.ErrClosed

	// ErrOpen is returned when a table file cannot be opened for reading.
	ErrOpen = native.ErrOpen

	// ErrOutOfRange is returned when a record index is outside the table.
	ErrOutOfRange = native.ErrOutOfRange

	// ErrUnsupported is returned when the table contains a field type this
	// release cannot decode yet, or when an operation (for example writing
	// with WithWrite in this release) is not implemented yet.
	ErrUnsupported = native.ErrUnsupported

	// ErrReadOnly is returned by Insert, Update, and Delete when the table
	// was not opened with WithWrite.
	ErrReadOnly = errors.New("table was opened read-only")

	// ErrWriteFlush is returned by Insert, Update, and Delete when pxlib
	// accepted the change but it could not be confirmed on disk (the file
	// flush failed). The change stays pending in the table: a successful
	// Close writes it out, a failed Close reports ErrCloseFlush. Use
	// errors.Is to identify this error and keep the table open to persist
	// the change.
	ErrWriteFlush = errors.New("the written record could not be confirmed on disk; it stays pending until Close")

	// ErrCloseFlush is returned by Close when a pending record could not
	// be written to the file at close time. The record is lost; reopen
	// the table to see what was actually stored.
	ErrCloseFlush = native.ErrCloseFlush

	// ErrTableModified is returned by Rows when the table was modified
	// through the same Table (or a copy of it) while the iteration was
	// running. The iteration ends with this single error.
	ErrTableModified = errors.New("table was modified during iteration")

	// ErrInvalidValue is returned when a value does not fit its target
	// field: wrong Go type, an out-of-range number or time, a string
	// longer than the field after encoding, an unknown field name in
	// Update, or a change set without changes.
	ErrInvalidValue = errors.New("value does not fit the field")

	// ErrUnknownEncoding is returned by Open when an encoding option names
	// an encoding this release does not support.
	ErrUnknownEncoding = errors.New("unknown encoding name")

	// ErrUndecodable is returned when a field name or text field contains a
	// byte that the selected code page does not map. Reopen the table with
	// WithEncoding or WithFieldNameEncoding to choose the code page.
	ErrUndecodable = errors.New("byte is not mapped by the selected code page")

	// ErrAlphaNUL is returned by Read when an Alpha field holds a NUL byte
	// before the end of the field with data after it: a NUL embedded in the
	// value by a foreign writer. The value after the NUL cannot be recovered
	// without guessing, so the field is reported instead of being silently
	// truncated. NUL padding after a value and a full-width field without a
	// NUL are valid and read exactly as stored. gopxlib never writes such a
	// value: Insert rejects NUL bytes in Alpha.
	ErrAlphaNUL = native.ErrAlphaNUL
)
