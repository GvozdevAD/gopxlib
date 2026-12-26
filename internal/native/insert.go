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
	// ValueKeep marks a field of an update that is not part of the change
	// set: the C side decodes it from the record's stored bytes, so the
	// field keeps its exact stored content. Only UpdateRecord may use it.
	ValueKeep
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

// copyInValue fills cv from v and returns the C-owned payload buffer
// (nil when there is none). cgo forbids Go pointers inside a struct
// passed to C, so the text and bytes payloads live in C memory for the
// duration of the call and must be released after it returns.
func copyInValue(v InsertValue, i int, op string, cv *C.gpx_in_value) (unsafe.Pointer, error) {
	if v.IsNull {
		cv.isnull = 1
		return nil, nil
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
				return nil, fmt.Errorf("%s: field %d: out of memory", op, i)
			}
			C.memcpy(unsafe.Pointer(buf), unsafe.Pointer(&v.Text[0]), C.size_t(len(v.Text)))
			*(*byte)(unsafe.Add(unsafe.Pointer(buf), len(v.Text))) = 0
			cv.text = buf
			return unsafe.Pointer(buf), nil
		}
	case ValueBytes:
		cv.kind = C.int(C.GPX_IN_KIND_BYTES)
		cv.byteslen = C.int(len(v.Bytes))
		if len(v.Bytes) > 0 {
			buf := C.gpx_in_alloc(C.int(len(v.Bytes)))
			if buf == nil {
				return nil, fmt.Errorf("%s: field %d: out of memory", op, i)
			}
			C.memcpy(unsafe.Pointer(buf), unsafe.Pointer(&v.Bytes[0]), C.size_t(len(v.Bytes)))
			cv.bytes = buf
			return unsafe.Pointer(buf), nil
		}
	case ValueKeep:
		cv.kind = C.int(C.GPX_IN_KIND_KEEP)
	default:
		return nil, fmt.Errorf("%s: field %d has no value kind", op, i)
	}
	return nil, nil
}

// releaseOwned frees the C-owned payload buffers of a write call.
func releaseOwned(bufs ...unsafe.Pointer) {
	for _, b := range bufs {
		if b != nil {
			C.gpx_in_free((*C.uchar)(b))
		}
	}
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
	// C-owned payload copies: released once the call has returned.
	owned := make([]unsafe.Pointer, len(vals))
	fail := func(err error) (int, error) {
		releaseOwned(owned...)
		t.mu.Unlock()
		return -1, err
	}
	for i, v := range vals {
		buf, err := copyInValue(v, i, "insert record", &cvals[i])
		if err != nil {
			return fail(err)
		}
		owned[i] = buf
	}
	pxMu.Lock()
	recno := C.gpx_table_insert(t.c, &cvals[0], C.int(len(vals)))
	var msg string
	if recno < 0 {
		msg = C.GoString(C.gpx_table_message(t.c))
	}
	pxMu.Unlock()
	releaseOwned(owned...)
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

// UpdateRecord replaces the record at recno in place. vals must cover
// every field of the table in on-disk field order: a ValueKeep entry
// keeps the field's stored bytes, every other entry replaces it. The
// values must already be validated; the C side only re-checks that each
// value kind matches the field type and rejects a BCD field.
//
// The record count and every other record are unchanged.
//
// UpdateRecord returns ErrClosed once the table has been closed.
func (t *Table) UpdateRecord(recno int, vals []InsertValue) error {
	if len(vals) == 0 {
		return errors.New("update record: no values given")
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return fmt.Errorf("update record %d: %w", recno, ErrClosed)
	}
	op := fmt.Sprintf("update record %d", recno)
	cvals := make([]C.gpx_in_value, len(vals))
	// C-owned payload copies: released once the call has returned.
	owned := make([]unsafe.Pointer, len(vals))
	fail := func(err error) error {
		releaseOwned(owned...)
		t.mu.Unlock()
		return err
	}
	for i, v := range vals {
		buf, err := copyInValue(v, i, op, &cvals[i])
		if err != nil {
			return fail(err)
		}
		owned[i] = buf
	}
	pxMu.Lock()
	rc := C.gpx_table_update(t.c, &cvals[0], C.int(len(vals)), C.int(recno))
	var msg string
	if rc != 0 {
		msg = C.GoString(C.gpx_table_message(t.c))
	}
	pxMu.Unlock()
	releaseOwned(owned...)
	if rc != 0 {
		// The failure paths return without the success path's trailing
		// Unlock; release the per-table lock here.
		t.mu.Unlock()
		switch {
		case rc == C.int(C.GPX_UPDATE_NOT_PERSISTED):
			// pxlib accepted the record; only persistence failed, so it
			// stays pending until Close. A sentinel lets the caller tell
			// this apart from a rejected record.
			if msg != "" {
				return fmt.Errorf("%s: %w: %s", op, ErrUpdateFlush, msg)
			}
			return fmt.Errorf("%s: %w", op, ErrUpdateFlush)
		case rc == C.GPX_ERR_AUTOINC_NULL:
			// The record's AutoInc field is NULL; pxlib would replace it
			// with a generated counter value and advance the header
			// counter, so the update is rejected instead of corrupting
			// both.
			if msg != "" {
				return fmt.Errorf("%s: %w: %s", op, ErrUnsupported, msg)
			}
			return fmt.Errorf("%s: %w", op, ErrUnsupported)
		case rc == C.GPX_ERR_ALPHA_NUL:
			// An Alpha field of the record holds a NUL with data after it;
			// pxlib would lose the bytes after the NUL, so the update is
			// rejected instead of writing a corrupted field.
			if msg != "" {
				return fmt.Errorf("%s: %w: %s", op, ErrAlphaNUL, msg)
			}
			return fmt.Errorf("%s: %w", op, ErrAlphaNUL)
		}
		if msg != "" {
			return fmt.Errorf("%s: %s", op, msg)
		}
		return fmt.Errorf("%s: pxlib rejected the call", op)
	}
	// The record is durable in pxlib's view; mark the table as modified so
	// an in-progress iteration can notice. t.mu is still held.
	t.generation++
	t.mu.Unlock()
	return nil
}

// DeleteRecord removes the record at recno: the record disappears, the
// records after it shift to its position, and the record count is
// decremented. There is no transaction: a failure of the block repack or
// the header rewrite in the middle leaves the table file in a mixed
// state, and a repeat of the call on the same file is not promised. The
// file does not shrink: pxlib keeps the data block, and a later insert
// may reuse the freed space.
//
// DeleteRecord returns ErrClosed once the table has been closed.
func (t *Table) DeleteRecord(recno int) error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return fmt.Errorf("delete record %d: %w", recno, ErrClosed)
	}
	op := fmt.Sprintf("delete record %d", recno)
	pxMu.Lock()
	rc := C.gpx_table_delete(t.c, C.int(recno))
	var msg string
	if rc != 0 {
		msg = C.GoString(C.gpx_table_message(t.c))
	}
	pxMu.Unlock()
	if rc != 0 {
		t.mu.Unlock()
		if rc == C.int(C.GPX_DELETE_NOT_PERSISTED) {
			// pxlib accepted the delete; only persistence failed, so it
			// stays pending until Close. A sentinel lets the caller tell
			// this apart from a rejected call.
			if msg != "" {
				return fmt.Errorf("%s: %w: %s", op, ErrDeleteFlush, msg)
			}
			return fmt.Errorf("%s: %w", op, ErrDeleteFlush)
		}
		if rc == C.GPX_ERR_LAST_RECORD_IN_BLOCK {
			// The delete would leave the record's data block empty, which
			// pxlib 0.6.10 corrupts; the file was not touched.
			if msg != "" {
				return fmt.Errorf("%s: %w: %s", op, ErrUnsupported, msg)
			}
			return fmt.Errorf("%s: %w", op, ErrUnsupported)
		}
		if msg != "" {
			return fmt.Errorf("%s: %s", op, msg)
		}
		return fmt.Errorf("%s: pxlib rejected the call", op)
	}
	// The delete is durable in pxlib's view; mark the table as modified so
	// an in-progress iteration can notice. t.mu is still held.
	t.generation++
	t.mu.Unlock()
	return nil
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
