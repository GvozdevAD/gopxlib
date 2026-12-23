package native

/*
#include "table.h"
*/
import "C"

import (
	"errors"
	"fmt"
)

// Kind is the Paradox field type stored in the table header.
type Kind int

// Field kinds in Paradox 5+ order. Codes without a known type map to
// KindUnknown instead of panicking.
const (
	KindUnknown Kind = iota
	KindAlpha
	KindDate
	KindShort
	KindLong
	KindCurrency
	KindNumber
	KindLogical
	KindMemoBLOB
	KindBLOB
	KindFmtMemoBLOB
	KindOLE
	KindGraphic
	KindTime
	KindTimestamp
	KindAutoInc
	KindBCD
	KindBytes
)

var kindNames = [...]string{
	"Unknown", "Alpha", "Date", "Short", "Long", "Currency", "Number",
	"Logical", "MemoBLOB", "BLOB", "FmtMemoBLOB", "OLE", "Graphic",
	"Time", "Timestamp", "AutoInc", "BCD", "Bytes",
}

// String returns the kind name for diagnostics.
func (k Kind) String() string {
	if k >= 0 && int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "Kind(unknown)"
}

// KindFromCode maps a raw Paradox type code to a Kind. Codes without a
// known Paradox type map to KindUnknown.
func KindFromCode(code byte) Kind {
	switch code {
	case 0x01:
		return KindAlpha
	case 0x02:
		return KindDate
	case 0x03:
		return KindShort
	case 0x04:
		return KindLong
	case 0x05:
		return KindCurrency
	case 0x06:
		return KindNumber
	case 0x09:
		return KindLogical
	case 0x0C:
		return KindMemoBLOB
	case 0x0D:
		return KindBLOB
	case 0x0E:
		return KindFmtMemoBLOB
	case 0x0F:
		return KindOLE
	case 0x10:
		return KindGraphic
	case 0x14:
		return KindTime
	case 0x15:
		return KindTimestamp
	case 0x16:
		return KindAutoInc
	case 0x17:
		return KindBCD
	case 0x18:
		return KindBytes
	default:
		return KindUnknown
	}
}

// field describes one column of a Paradox table. It is a value copy taken
// from pxlib; no pointer into C memory escapes.
type field struct {
	Name    string
	Kind    Kind
	RawType byte
	Size    int
	Scale   int
}

// Fields returns a copy of the table's field metadata in on-disk order.
//
// Fields returns ErrClosed once the table has been closed.
func (t *Table) Fields() ([]field, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, fmt.Errorf("read schema: %w", ErrClosed)
	}
	pxMu.Lock()
	var def *C.gpx_field
	n := C.gpx_table_fields(t.c, &def)
	if n < 0 {
		msg := C.GoString(C.gpx_table_message(t.c))
		pxMu.Unlock()
		if msg != "" {
			return nil, fmt.Errorf("read schema: %s", msg)
		}
		return nil, errors.New("read schema: pxlib rejected the call")
	}
	out := make([]field, 0, int(n))
	for i := C.int(0); i < n; i++ {
		f := C.gpx_fields_at(def, i)
		if f == nil {
			C.gpx_fields_free(def, n)
			pxMu.Unlock()
			return nil, fmt.Errorf("read schema: pxlib returned field %d as NULL", i)
		}
		out = append(out, field{
			Name:    C.GoString(f.name),
			Kind:    KindFromCode(byte(f.code)),
			RawType: byte(f.code),
			Size:    int(f.size),
			Scale:   int(f.scale),
		})
	}
	C.gpx_fields_free(def, n)
	pxMu.Unlock()
	return out, nil
}
