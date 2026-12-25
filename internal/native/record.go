package native

/*
#include "table.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"io"
	"unsafe"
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
	Scale   int    // field scale (px_fdc), meaningful for BCD
	BCD     []byte // raw 17 BCD bytes, when Kind == KindBCD and !IsNull
	Bytes   []byte // raw bytes, when Kind == KindBytes
	Blob    []byte // raw field (value prefix + descriptor), when Kind is a BLOB kind
}

// FieldDecodeError describes a rejected column by position. Its name must
// come from the table's decoded schema, which lives in the public package.
// Err carries the distinguishable cause for errors.Is when one applies;
// a nil Err keeps the plain "cannot decode" text.
type FieldDecodeError struct {
	Column int
	Kind   Kind
	Size   int
	Err    error
}

func (e *FieldDecodeError) Error() string {
	base := fmt.Sprintf("cannot decode %s field of width %d bytes", e.Kind, e.Size)
	if e.Err == nil {
		return base
	}
	return base + ": " + e.Err.Error()
}

// Unwrap exposes the distinguishable cause for errors.Is.
func (e *FieldDecodeError) Unwrap() error { return e.Err }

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
		case KindLong, KindAutoInc, KindDate, KindTime:
			var isnull C.int
			var v C.long
			if C.gpx_field_long(t.c, buf, i, &isnull, &v) != 0 {
				return nil, &FieldDecodeError{Column: int(i), Kind: kind, Size: int(f.size)}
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
				return nil, &FieldDecodeError{Column: int(i), Kind: kind, Size: int(f.size)}
			}
			if isnull != 0 {
				out = append(out, Value{Name: name, Kind: kind, IsNull: true})
			} else {
				out = append(out, Value{Name: name, Kind: kind, Short: int16(v)})
			}
		case KindNumber, KindCurrency, KindTimestamp:
			var isnull C.int
			var v C.double
			if C.gpx_field_double(t.c, buf, i, &isnull, &v) != 0 {
				return nil, &FieldDecodeError{Column: int(i), Kind: kind, Size: int(f.size)}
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
				return nil, &FieldDecodeError{Column: int(i), Kind: kind, Size: int(f.size)}
			}
			if isnull != 0 {
				out = append(out, Value{Name: name, Kind: kind, IsNull: true})
			} else {
				out = append(out, Value{Name: name, Kind: kind, Logical: v != 0})
			}
		case KindAlpha:
			var s *C.char
			rc := C.gpx_field_alpha(t.c, buf, i, &s)
			if rc == C.GPX_ERR_ALPHA_NUL {
				// A NUL embedded in the value by a foreign writer: report
				// it with a distinguishable sentinel instead of silently
				// truncating at the first NUL.
				return nil, &FieldDecodeError{Column: int(i), Kind: kind, Size: int(f.size), Err: ErrAlphaNUL}
			}
			if rc != 0 {
				return nil, &FieldDecodeError{Column: int(i), Kind: kind, Size: int(f.size)}
			}
			if s == nil {
				out = append(out, Value{Name: name, Kind: kind, IsNull: true})
			} else {
				// Paradox pads Alpha fields with NUL bytes; the C side verified
				// the first NUL is padding (or absent), so GoString stops
				// exactly at the end of the value and significant spaces are
				// preserved as stored.
				out = append(out, Value{Name: name, Kind: kind, Alpha: C.GoString(s)})
				C.gpx_alpha_free(t.c, s)
			}
		case KindBCD:
			var raw [17]byte
			if C.gpx_field_bcd(t.c, buf, i, unsafe.Pointer(&raw[0])) != 0 {
				return nil, &FieldDecodeError{Column: int(i), Kind: kind, Size: int(f.size)}
			}
			if raw[0] == 0 {
				// PX_get_data_bcd (pxlib 0.6.10, line 3594) treats a field as
				// NULL when its FIRST byte is zero, regardless of the remaining
				// 16 bytes; the scale and digits are not read in that case.
				out = append(out, Value{Name: name, Kind: kind, IsNull: true})
			} else {
				// Copy the raw 17 bytes into Go memory; the Row decodes the
				// sign, scale, and 32 packed decimal digits without a locale.
				bcd := make([]byte, 17)
				copy(bcd, raw[:])
				out = append(out, Value{Name: name, Kind: kind, Scale: int(f.scale), BCD: bcd})
			}
		case KindMemoBLOB, KindBLOB:
			// A field must contain the entire ten-byte descriptor. Check
			// before indexing the Go buffer, even for malformed zero widths.
			size := int(f.size)
			if size < 10 {
				return nil, &FieldDecodeError{Column: int(i), Kind: kind, Size: size}
			}
			raw := make([]byte, size)
			switch C.gpx_field_blob(t.c, buf, i, unsafe.Pointer(&raw[0]), C.int(size)) {
			case C.GPX_OK:
				out = append(out, Value{Name: name, Kind: kind, Blob: raw})
			case C.GPX_ERR_ENCRYPTED_BLOB:
				return nil, fmt.Errorf("%w: encrypted BLOB: %w", &FieldDecodeError{Column: int(i), Kind: kind, Size: size}, ErrUnsupported)
			default:
				return nil, &FieldDecodeError{Column: int(i), Kind: kind, Size: size}
			}
		case KindBytes:
			size := int(f.size)
			raw := make([]byte, size)
			if size > 0 {
				if C.gpx_field_bytes(t.c, buf, i, unsafe.Pointer(&raw[0]), C.int(size), nil) != 0 {
					return nil, &FieldDecodeError{Column: int(i), Kind: kind, Size: int(f.size)}
				}
			}
			// A full copy of the fixed-width field, including an all-zero or
			// zero-length value; it is never reported as NULL.
			out = append(out, Value{Name: name, Kind: kind, Bytes: raw})
		default:
			out = append(out, Value{Name: name, Kind: kind})
		}
	}
	return out, nil
}
