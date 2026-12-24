package gopxlib

import "github.com/GvozdevAD/gopxlib/internal/native"

// Kind is the Paradox field type of a column.
type Kind = native.Kind

// Field kinds. Raw Paradox type codes without a known type map to
// KindUnknown.
const (
	// KindUnknown is returned for type codes Paradox does not define.
	KindUnknown = native.KindUnknown
	// KindAlpha is a fixed-length text field.
	KindAlpha = native.KindAlpha
	// KindDate is a calendar date field.
	KindDate = native.KindDate
	// KindShort is a 16-bit integer field.
	KindShort = native.KindShort
	// KindLong is a 32-bit integer field.
	KindLong = native.KindLong
	// KindCurrency is a monetary value stored as a double.
	KindCurrency = native.KindCurrency
	// KindNumber is a double-precision number field.
	KindNumber = native.KindNumber
	// KindLogical is a boolean field.
	KindLogical = native.KindLogical
	// KindMemoBLOB is a text memo field. Read values decode to a UTF-8
	// string with the data encoding, or to NULL. The value is stored
	// inline in the record or externally in a .mb/.MB file; see
	// WithBlobFile.
	KindMemoBLOB = native.KindMemoBLOB
	// KindBLOB is a binary field. Read values return an independent []byte
	// copy of the stored value, or NULL. The value is stored inline in the
	// record or externally in a .mb/.MB file; see WithBlobFile.
	KindBLOB = native.KindBLOB
	// KindFmtMemoBLOB is a formatted memo field. Read values are not
	// supported and the read fails with ErrUnsupported.
	KindFmtMemoBLOB = native.KindFmtMemoBLOB
	// KindOLE is an OLE object field. Read values are not supported and the
	// read fails with ErrUnsupported.
	KindOLE = native.KindOLE
	// KindGraphic is a graphic field. Read values are not supported and the
	// read fails with ErrUnsupported.
	KindGraphic = native.KindGraphic
	// KindTime is a time-of-day field.
	KindTime = native.KindTime
	// KindTimestamp is a date-time field with milliseconds.
	KindTimestamp = native.KindTimestamp
	// KindAutoInc is an auto-increment field.
	KindAutoInc = native.KindAutoInc
	// KindBCD is a binary-coded decimal field read as a string with the declared scale.
	KindBCD = native.KindBCD
	// KindBytes is a fixed-length binary field read as a byte slice.
	KindBytes = native.KindBytes
)

// KindFromCode maps a raw Paradox type code to a Kind. Codes without a
// known Paradox type map to KindUnknown.
func KindFromCode(code byte) Kind {
	return native.KindFromCode(code)
}

// Field describes one column of a Paradox table: its name, type, size, and
// decimal scale.
type Field struct {
	// Name is the column name as stored in the table header.
	Name string
	// Kind is the Paradox field type, or KindUnknown when RawType has no
	// known mapping.
	Kind Kind
	// RawType is the raw Paradox type code as stored in the table header.
	// It is preserved for diagnosis of old databases and for extending
	// type support; Kind collapses it into a Go type.
	RawType byte
	// Size is the field length in bytes as stored in the table header.
	Size int
	// Scale is the declared number of decimal places.
	Scale int
}

// Fields returns the table's columns in on-disk order. The returned slice
// is a copy: appending to or mutating it does not affect the table or a
// later call.
//
// Fields returns ErrClosed once the table has been closed.
func (t *Table) Fields() ([]Field, error) {
	if t == nil || t.t == nil {
		return nil, ErrClosed
	}
	src, err := t.t.Fields()
	if err != nil {
		return nil, err
	}
	out := make([]Field, len(src))
	for i, v := range src {
		name := v.Name
		if i < len(t.names) {
			name = t.names[i]
		}
		out[i] = Field{Name: name, Kind: v.Kind, RawType: v.RawType, Size: v.Size, Scale: v.Scale}
	}
	return out, nil
}
