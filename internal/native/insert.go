package native

/*
#include <string.h>
#include "table.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// ValueKind selects which payload field of an InsertValue is used.
type ValueKind int

const (
	// ValueInt carries Int: Short, Long, AutoInc, Date (one-based day
	// number), Time (whole milliseconds past midnight), Logical (0/1).
	ValueInt ValueKind = iota
	// ValueDouble carries Double: Number, Currency, Timestamp
	// (oneBasedDay*86400000 + millisecondsSinceMidnight).
	ValueDouble
	// ValueText carries Text: Alpha bytes already encoded in the table's
	// code page.
	ValueText
	// ValueBytes carries Bytes: exactly the field's width in bytes.
	ValueBytes
)

// InsertValue is one input value of a record, in on-disk field order.
// IsNull selects a NULL field and all other fields are ignored.
type InsertValue struct {
	IsNull bool
	Kind   ValueKind
	Int    int64
	Double float64
	Text   []byte
	Bytes  []byte
}

// InsertRecord writes one record covering every field of the table in
// on-disk field order. The values must already be validated; the C side
// only re-checks that each value kind matches the field type.
//
// InsertRecord returns the record number pxlib assigned. It is not
// necessarily the previous record count: pxlib may reuse a free position.
//
// InsertRecord returns ErrClosed once the table has been closed.
func (t *Table) InsertRecord(vals []InsertValue) (int, error) {
	if len(vals) == 0 {
		return -1, errors.New("insert record: no values given")
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return -1, fmt.Errorf("insert record: %w", ErrClosed)
	}
	cvals := make([]C.gpx_in_value, len(vals))
	// C-owned payload copies: cgo forbids Go pointers inside a struct
	// passed to C, so the text and bytes payloads live in C memory for the
	// duration of the call and are released after it returns.
	owned := make([]unsafe.Pointer, len(vals))
	fail := func(err error) (int, error) {
		for _, b := range owned {
			if b != nil {
				C.gpx_in_free((*C.uchar)(b))
			}
		}
		t.mu.Unlock()
		return -1, err
	}
	for i, v := range vals {
		cv := &cvals[i]
		if v.IsNull {
			cv.isnull = 1
			continue
		}
		switch v.Kind {
		case ValueInt:
			cv.kind = C.int(C.GPX_IN_KIND_INT)
			cv.ival = C.long(v.Int)
		case ValueDouble:
			cv.kind = C.int(C.GPX_IN_KIND_DOUBLE)
			cv.dval = C.double(v.Double)
		case ValueText:
			cv.kind = C.int(C.GPX_IN_KIND_TEXT)
			cv.textlen = C.int(len(v.Text))
			if len(v.Text) > 0 {
				buf := C.gpx_in_alloc(C.int(len(v.Text)) + 1)
				if buf == nil {
					return fail(fmt.Errorf("insert record: field %d: out of memory", i))
				}
				C.memcpy(unsafe.Pointer(buf), unsafe.Pointer(&v.Text[0]), C.size_t(len(v.Text)))
				*(*byte)(unsafe.Add(unsafe.Pointer(buf), len(v.Text))) = 0
				owned[i] = unsafe.Pointer(buf)
				cv.text = buf
			}
		case ValueBytes:
			cv.kind = C.int(C.GPX_IN_KIND_BYTES)
			cv.byteslen = C.int(len(v.Bytes))
			if len(v.Bytes) > 0 {
				buf := C.gpx_in_alloc(C.int(len(v.Bytes)))
				if buf == nil {
					return fail(fmt.Errorf("insert record: field %d: out of memory", i))
				}
				C.memcpy(unsafe.Pointer(buf), unsafe.Pointer(&v.Bytes[0]), C.size_t(len(v.Bytes)))
				owned[i] = unsafe.Pointer(buf)
				cv.bytes = buf
			}
		default:
			return fail(fmt.Errorf("insert record: field %d has no value kind", i))
		}
	}
	pxMu.Lock()
	recno := C.gpx_table_insert(t.c, &cvals[0], C.int(len(vals)))
	var msg string
	if recno < 0 {
		msg = C.GoString(C.gpx_table_message(t.c))
	}
	pxMu.Unlock()
	for _, b := range owned {
		if b != nil {
			C.gpx_in_free((*C.uchar)(b))
		}
	}
	if recno < 0 {
		// The failure paths below return without the success path's
		// trailing Unlock; release the per-table lock here.
		t.mu.Unlock()
		if recno == C.int(C.GPX_INSERT_NOT_PERSISTED) {
			// pxlib accepted the record; only persistence failed, so it
			// stays pending until Close. A sentinel lets the caller tell
			// this apart from a rejected record.
			if msg != "" {
				return -1, fmt.Errorf("insert record: %w: %s", ErrInsertFlush, msg)
			}
			return -1, fmt.Errorf("insert record: %w", ErrInsertFlush)
		}
		if msg != "" {
			return -1, fmt.Errorf("insert record: %s", msg)
		}
		return -1, errors.New("insert record: pxlib rejected the call")
	}
	// The record is durable in pxlib's view; mark the table as modified so
	// an in-progress iteration can notice. t.mu is still held.
	t.generation++
	t.mu.Unlock()
	return int(recno), nil
}

// Generation reports the modification counter: it changes after every
// successful write and is stable for a read-only table. Iteration compares
// it to detect a table modified while it is running.
//
// Generation returns ErrClosed once the table has been closed.
func (t *Table) Generation() (uint64, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return 0, fmt.Errorf("read generation: %w", ErrClosed)
	}
	return t.generation, nil
}
