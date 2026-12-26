// Package native isolates pxlib's C API from the public gopxlib package.
package native

/*
// The pxlib link mode is selected by the files in this package, not by
// #cgo build constraints, because #cgo constraint tokens are OR-ed: a
// condition that needs both a positive and a negative tag cannot be
// written in one directive. Each mode file therefore carries its own
// #cgo lines, guarded by a //go:build expression.
//
// Bundled pxlib (the default, no special tags) is selected by
// cgo_bundled.go; the external modes by cgo_static.go and
// cgo_dynamic.go. pxlib uses libm on the UNIX targets.
#cgo linux darwin LDFLAGS: -lm
#include "table.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"unsafe"
)

var (
	// ErrClosed is returned by operations on a closed table.
	ErrClosed = errors.New("table is closed")

	// ErrOpen is returned when a table file cannot be opened for reading.
	ErrOpen = errors.New("pxlib could not open table")

	// ErrOutOfRange is returned when a record index is outside the table.
	ErrOutOfRange = errors.New("record index out of range")

	// ErrUnsupported is returned when a field type cannot be decoded or an
	// operation is not implemented in this release yet.
	ErrUnsupported = errors.New("field type is not supported")

	// ErrInsertFlush is returned by InsertRecord when pxlib accepted the
	// record but the file could not be flushed or sized; the record stays
	// pending until Close writes it out.
	ErrInsertFlush = errors.New("the inserted record could not be written to the file")

	// ErrUpdateFlush is returned by UpdateRecord when pxlib accepted the
	// record but the file could not be flushed; the record stays pending
	// until Close writes it out.
	ErrUpdateFlush = errors.New("the updated record could not be written to the file")

	// ErrDeleteFlush is returned by DeleteRecord when pxlib accepted the
	// deletion but the file could not be flushed; the deletion stays
	// pending until Close writes it out.
	ErrDeleteFlush = errors.New("the deleted record could not be written to the file")

	// ErrCloseFlush is returned by Close when a pending record could not be
	// written to the file at close time.
	ErrCloseFlush = errors.New("the pending record could not be written to the file at close")

	// ErrAlphaNUL is returned by ReadRecord when an Alpha field holds a NUL
	// byte before the end of the field with data after it: a NUL embedded
	// in the value by a foreign writer. Returning the prefix would silently
	// drop data, so the field is reported as undecodable.
	ErrAlphaNUL = errors.New("alpha field contains an embedded NUL byte; the value after it cannot be recovered")
)

// pxMu serializes every pxlib call and the process-wide PX_boot/PX_shutdown
// pair, so the C side needs no lock of its own.
var pxMu sync.Mutex

// Table is one open Paradox table. Its C state is shared, so copying a
// Table value would share its close state; callers should pass a pointer.
type Table struct {
	c *C.gpx_table

	mu     sync.Mutex
	closed bool
	// generation changes after every successful write so an in-progress
	// iteration can notice the modification.
	generation uint64
}

// OpenTable opens path read-only. The path must not contain a NUL byte.
func OpenTable(path string) (*Table, error) {
	return openTable(path, false)
}

// OpenTableForWrite opens path for reading and writing. A file the OS
// denies for writing returns an error wrapping fs.ErrPermission.
func OpenTableForWrite(path string) (*Table, error) {
	return openTable(path, true)
}

func openTable(path string, write bool) (*Table, error) {
	if path == "" || strings.IndexByte(path, 0) >= 0 {
		return nil, &os.PathError{Op: "open", Path: path, Err: fs.ErrInvalid}
	}
	name := C.CString(path)
	defer C.free(unsafe.Pointer(name))

	pxMu.Lock()
	var c *C.gpx_table
	if write {
		c = C.gpx_table_open_for_write(name)
	} else {
		c = C.gpx_table_open(name)
	}
	status := C.gpx_table_status(c)
	msg := C.GoString(C.gpx_table_message(c))
	if c == nil || status != 0 {
		if c != nil {
			C.gpx_table_close(c)
		}
		pxMu.Unlock()
		return nil, openError(path, status, msg)
	}
	pxMu.Unlock()
	return &Table{c: c}, nil
}

func openError(path string, status C.int, msg string) error {
	switch status {
	case C.GPX_ERR_MISSING:
		return &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
	case C.GPX_ERR_UNREADABLE, C.GPX_ERR_NOT_WRITABLE:
		return &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
	}
	if msg != "" {
		return fmt.Errorf("open %q: %w: %s", path, ErrOpen, msg)
	}
	return fmt.Errorf("open %q: %w", path, ErrOpen)
}

// Count returns the number of records in the table.
func (t *Table) Count() (int, error) {
	n, err := t.query("count records", func() C.long { return C.gpx_table_num_records(t.c) })
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// CodePage returns the code page stored in the Paradox header
// (px_doscodepage), or 0 when the header has no usable value.
func (t *Table) CodePage() (int, error) {
	n, err := t.query("read code page", func() C.long { return C.long(C.gpx_table_codepage(t.c)) })
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// WriteRecordSize rejects headers outside the supported write subset.
func (t *Table) WriteRecordSize() (int, error) {
	n, err := t.query("check write header", func() C.long { return C.long(C.gpx_table_write_recordsize(t.c)) })
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, fmt.Errorf("unsupported header for writing: %w", ErrUnsupported)
	}
	return int(n), nil
}

// Closed reports whether the shared handle was closed.
func (t *Table) Closed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

// HeaderMeta is a snapshot of the Paradox header, owned by Go and valid
// after Close.
type HeaderMeta struct {
	FormatVersion int  // File format in tenths, e.g. 70 or 35.
	CodePage      int  // Header code page, 0 when absent.
	SortOrder     int  // Header sort order byte, 0-255.
	Encrypted     bool // The header has an encryption marker.
	AutoInc       int  // Raw header counter.
	NumRecords    int
	NumFields     int
	TableName     string
}

// HeaderMeta returns a snapshot of the Paradox header values.
func (t *Table) HeaderMeta() (HeaderMeta, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return HeaderMeta{}, fmt.Errorf("read header metadata: %w", ErrClosed)
	}
	pxMu.Lock()
	var m C.gpx_header_meta
	rc := C.gpx_table_header_meta(t.c, &m)
	if rc == 0 {
		name := C.GoString(m.tablename)
		C.gpx_header_meta_free(&m)
		pxMu.Unlock()
		return HeaderMeta{
			FormatVersion: int(m.formatversion),
			CodePage:      int(m.codepage),
			SortOrder:     int(m.sortorder),
			Encrypted:     m.encrypted != 0,
			AutoInc:       int(m.autoinc),
			NumRecords:    int(m.numrecords),
			NumFields:     int(m.numfields),
			TableName:     name,
		}, nil
	}
	pxMu.Unlock()
	return HeaderMeta{}, errors.New("read header metadata: pxlib rejected the call")
}

// query runs one pxlib query and applies the Go error contract.
func (t *Table) query(op string, call func() C.long) (C.long, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return 0, fmt.Errorf("%s: %w", op, ErrClosed)
	}
	pxMu.Lock()
	n := call()
	msg := C.GoString(C.gpx_table_message(t.c))
	pxMu.Unlock()
	if n < 0 {
		if msg != "" {
			return 0, fmt.Errorf("%s: %s", op, msg)
		}
		return 0, errors.New(op + ": pxlib rejected the call")
	}
	return n, nil
}

// Close releases the table's C resources. A second Close returns nil.
// Close returns an error wrapping ErrCloseFlush when a pending record
// could not be written to the file at close time.
func (t *Table) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	pxMu.Lock()
	rc := C.gpx_table_close(t.c)
	msg := ""
	if rc != 0 {
		msg = C.GoString(C.gpx_table_message(t.c))
	}
	pxMu.Unlock()
	t.c = nil
	t.closed = true
	t.mu.Unlock()
	if rc != 0 {
		if msg != "" {
			return fmt.Errorf("close table: %w: %s", ErrCloseFlush, msg)
		}
		return fmt.Errorf("close table: %w", ErrCloseFlush)
	}
	return nil
}

// Version reports the pxlib version in use.
func Version() string {
	pxMu.Lock()
	defer pxMu.Unlock()
	var major, minor, patch C.int
	C.gpx_libversion(&major, &minor, &patch)
	return fmt.Sprintf("%d.%d.%d", major, minor, patch)
}
