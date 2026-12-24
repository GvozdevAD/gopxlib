package native

/*
#include "table.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"io"
)

// Value is one decoded field of a record, fully copied into Go memory.
// Kind tells the caller which value field holds the value; fields of a type
// this release cannot decode keep IsNull false and zero values.
type Value struct {
	Name    string
	Kind    Kind
	IsNull  bool
	Long    int32
	Short   int16
	Number  float64
	Logical bool
	Alpha   string
}

// ReadRecord decodes record index into Go-owned values in on-disk field
// order. The index must already be checked against Count; pxlib repeats the
// bounds check in C.
//
// ReadRecord returns ErrClosed once the table has been closed.
func (t *Table) ReadRecord(index int) (out []Value, err error) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil, fmt.Errorf("read record: %w", ErrClosed)
	}
	defer t.mu.Unlock()

	pxMu.Lock()
	defer pxMu.Unlock()

	var n C.int
	var def *C.gpx_field
	var buf *C.char
	defer func() {
		if def != nil {
			C.gpx_fields_free(def, n)
		}
		if buf != nil {
			C.gpx_record_free(buf)
		}
	}()

	n = C.gpx_table_fields(t.c, &def)
	if n < 0 {
		msg := C.GoString(C.gpx_table_message(t.c))
		if msg != "" {
			return nil, fmt.Errorf("read record: %s", msg)
		}
		return nil, errors.New("read record: pxlib rejected the call")
	}
	status := C.gpx_table_read_record(t.c, C.int(index), &buf)
	if status == C.GPX_ERR_TRUNCATED {
		return nil, fmt.Errorf("read record %d: %w", index, io.ErrUnexpectedEOF)
	}
	if status != 0 {
		msg := C.GoString(C.gpx_table_message(t.c))
		if msg != "" {
			return nil, fmt.Errorf("read record: %s", msg)
		}
		return nil, errors.New("read record: pxlib rejected the call")
	}
	out = make([]Value, 0, int(n))
	for i := C.int(0); i < n; i++ {
		f := C.gpx_fields_at(def, i)
		if f == nil {
			return nil, fmt.Errorf("read record: pxlib returned field %d as NULL", i)
		}
		name := C.GoString(f.name)
		kind := KindFromCode(byte(f.code))
		switch kind {
		case KindLong, KindAutoInc:
			var isnull C.int
			var v C.long
			if C.gpx_field_long(t.c, buf, i, &isnull, &v) != 0 {
				return nil, fmt.Errorf("read record: decode field %q as %s", name, kind)
			}
			if isnull != 0 {
				out = append(out, Value{Name: name, Kind: kind, IsNull: true})
			} else {
				out = append(out, Value{Name: name, Kind: kind, Long: int32(v)})
			}
		case KindShort:
			var isnull C.int
			var v C.short
			if C.gpx_field_short(t.c, buf, i, &isnull, &v) != 0 {
				return nil, fmt.Errorf("read record: decode field %q as Short", name)
			}
			if isnull != 0 {
				out = append(out, Value{Name: name, Kind: kind, IsNull: true})
			} else {
				out = append(out, Value{Name: name, Kind: kind, Short: int16(v)})
			}
		case KindNumber:
			var isnull C.int
			var v C.double
			if C.gpx_field_double(t.c, buf, i, &isnull, &v) != 0 {
				return nil, fmt.Errorf("read record: decode field %q as Number", name)
			}
			if isnull != 0 {
				out = append(out, Value{Name: name, Kind: kind, IsNull: true})
			} else {
				out = append(out, Value{Name: name, Kind: kind, Number: float64(v)})
			}
		case KindLogical:
			var isnull C.int
			var v C.char
			if C.gpx_field_byte(t.c, buf, i, &isnull, &v) != 0 {
				return nil, fmt.Errorf("read record: decode field %q as Logical", name)
			}
			if isnull != 0 {
				out = append(out, Value{Name: name, Kind: kind, IsNull: true})
			} else {
				out = append(out, Value{Name: name, Kind: kind, Logical: v != 0})
			}
		case KindAlpha:
			var s *C.char
			if C.gpx_field_alpha(t.c, buf, i, &s) != 0 {
				return nil, fmt.Errorf("read record: decode field %q as Alpha", name)
			}
			if s == nil {
				out = append(out, Value{Name: name, Kind: kind, IsNull: true})
			} else {
				// Paradox pads Alpha fields with NUL bytes; GoString stops at
				// the first NUL, so significant spaces are preserved as stored.
				out = append(out, Value{Name: name, Kind: kind, Alpha: C.GoString(s)})
				C.gpx_alpha_free(t.c, s)
			}
		default:
			out = append(out, Value{Name: name, Kind: kind})
		}
	}
	return out, nil
}
