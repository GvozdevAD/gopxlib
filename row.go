package gopxlib

import (
	"fmt"
	"slices"

	"github.com/GvozdevAD/gopxlib/internal/native"
)

// Row is a snapshot of one record. A Row holds decoded Go values and does
// not reference the Table, so it stays readable after Table.Close. Copying
// a Row shares its decoded values, which are immutable.
type Row struct {
	values []rowValue
}

// rowValue is one decoded field of a Row. Value is nil for a NULL field.
type rowValue struct {
	name  string
	value any // int32, int16, float64, bool, string, []byte, time.Time or time.Duration; nil for NULL
}

// Get returns the value of the field named name and whether the field is
// part of the row.
//
// A NULL field returns (nil, true); a name that is not part of the row
// returns (nil, false). A Long or AutoInc field returns an int32, a Short
// field returns an int16, a Number field returns a float64, a Logical field
// returns a bool, and an Alpha field returns the stored string: significant
// spaces are preserved and the NUL padding at the end of the field is
// dropped. A field filled to its full width without a NUL is a valid value
// and returns all of its bytes. An Alpha field whose first NUL is followed
// by a non-NUL byte within the field width (a NUL embedded in the value by
// a foreign writer) cannot be returned without losing data: Read reports
// it with an error satisfying errors.Is for ErrAlphaNUL instead of
// truncating silently. gopxlib never writes such a value; Insert rejects
// NUL bytes in Alpha.
//
// The Paradox integer format stores the sign in the top bit of the first
// byte: a nonnegative value v is stored as v with that bit set, a negative
// value as its two's complement with that bit cleared. The representable
// range is therefore -32767..32767 (Short) and
// -2147483647..2147483647 (Long and AutoInc). A stored all-zero field is
// NULL. A stored 0x8000 (Short) or 0x80000000 (Long and AutoInc) is the
// format's encoding of zero and is returned as 0 — not as NULL and not as
// a minimal negative integer.
//
// A Currency field returns a float64 that preserves the stored IEEE-754
// double; a BCD field returns a decimal string with exactly Field.Scale
// fractional digits (zero at scale 4 is "0.0000"); a Bytes field returns a
// fresh []byte copy of the full fixed-width value on every call, including
// leading and trailing zeros. A Date field returns a time.Time at 00:00:00
// UTC; a Time field returns a time.Duration measured from midnight; a
// Timestamp field returns a time.Time in UTC with millisecond precision.
//
// A BCD field whose first byte is zero is NULL, regardless of the remaining
// 16 bytes: pxlib 0.6.10 checks only that byte. A stored negative zero at
// scale 0 therefore has first byte 0x00 and reads as NULL, while the same
// value at scale > 0 reads as "-0.000…" (sign minus, all digits zero).
// gopxlib never writes BCD fields (Insert rejects them), so this only
// affects files written by other tools.
//
// A Memo returns a UTF-8 string decoded using the table's data encoding.
// Its length includes embedded NULs, line breaks and trailing spaces.
// A BLOB returns a fresh []byte on each call. A zero-length Memo or BLOB
// is reported as NULL.
func (r Row) Get(name string) (any, bool) {
	for _, v := range r.values {
		if v.name == name {
			// Bytes and BLOB fields return a fresh copy so the caller
			// may mutate its slice without affecting the row or later reads.
			if b, ok := v.value.([]byte); ok {
				return slices.Clone(b), true
			}
			return v.value, true
		}
	}
	return nil, false
}

// newRow builds a Row from decoded native values, or fails when the table
// contains a field type this release cannot decode or a text field holds a
// byte the selected code page does not map.
func (t *Table) newRow(index int, vals []native.Value) (Row, error) {
	row := Row{values: make([]rowValue, 0, len(vals))}
	for i, v := range vals {
		name := v.Name
		if i < len(t.names) {
			name = t.names[i]
		}
		switch {
		case v.IsNull:
			row.values = append(row.values, rowValue{name: name})
		case v.Kind == native.KindLong, v.Kind == native.KindAutoInc:
			row.values = append(row.values, rowValue{name: name, value: v.Long})
		case v.Kind == native.KindShort:
			row.values = append(row.values, rowValue{name: name, value: v.Short})
		case v.Kind == native.KindNumber || v.Kind == native.KindCurrency:
			row.values = append(row.values, rowValue{name: name, value: v.Number})
		case v.Kind == native.KindMemoBLOB, v.Kind == native.KindBLOB:
			value, err := t.readBlobValue(index, name, v)
			if err != nil {
				return Row{}, err
			}
			row.values = append(row.values, rowValue{name: name, value: value})
		case v.Kind == native.KindLogical:
			row.values = append(row.values, rowValue{name: name, value: v.Logical})
		case v.Kind == native.KindAlpha:
			s, err := t.data.decode(v.Alpha)
			if err != nil {
				return Row{}, fmt.Errorf("record %d: field %q: %w", index, name, err)
			}
			row.values = append(row.values, rowValue{name: name, value: s})
		case v.Kind == native.KindBCD:
			s, err := decodeBCD(v.BCD, v.Scale)
			if err != nil {
				return Row{}, fmt.Errorf("record %d: field %q: %w", index, name, err)
			}
			row.values = append(row.values, rowValue{name: name, value: s})
		case v.Kind == native.KindBytes:
			// A fresh copy each time so a later Get never sees earlier mutation.
			row.values = append(row.values, rowValue{name: name, value: slices.Clone(v.Bytes)})
		case v.Kind == native.KindDate:
			t, err := dateFromDay(v.Long)
			if err != nil {
				return Row{}, fmt.Errorf("read record %d: field %q: %w", index, name, err)
			}
			row.values = append(row.values, rowValue{name: name, value: t})
		case v.Kind == native.KindTime:
			d, err := timeFromMillis(v.Long)
			if err != nil {
				return Row{}, fmt.Errorf("read record %d: field %q: %w", index, name, err)
			}
			row.values = append(row.values, rowValue{name: name, value: d})
		case v.Kind == native.KindTimestamp:
			t, err := timeFromStamp(v.Number)
			if err != nil {
				return Row{}, fmt.Errorf("read record %d: field %q: %w", index, name, err)
			}
			row.values = append(row.values, rowValue{name: name, value: t})
		default:
			return Row{}, fmt.Errorf("read record %d: field %q has type %s: %w", index, name, v.Kind, ErrUnsupported)
		}
	}
	return row, nil
}

// decodeBCD renders a 17-byte Paradox BCD field as a decimal string with
// exactly scale fractional digits, without rounding through float64.
//
// Layout (matching pxlib's PX_get_data_bcd): byte 0 holds the sign (bit 7
// set means positive) and the scale (bits 0-5); bytes 1-16 hold 32 packed
// decimal digits, most significant first. For a negative value every digit
// nibble is stored complemented (d ^ 0x0F). A scale-0 field has no decimal
// point. A field whose first byte is zero is NULL: PX_get_data_bcd checks
// only that byte, and the caller reports it before this is reached; here it
// would instead render as "0" (or "0.<zeros>").
func decodeBCD(raw []byte, scale int) (string, error) {
	if len(raw) != 17 {
		return "", fmt.Errorf("BCD field must be 17 bytes, got %d", len(raw))
	}
	if scale < 0 || scale > 32 {
		return "", fmt.Errorf("BCD field scale %d out of range", scale)
	}
	neg := raw[0]&0x80 == 0
	if int(raw[0]&0x3f) != scale {
		return "", fmt.Errorf("BCD value scale %d does not match field scale %d", raw[0]&0x3f, scale)
	}
	sign := byte(0)
	if neg {
		sign = 0x0f
	}
	digits := make([]byte, 32)
	for i := range 32 {
		var nibble byte
		if i&1 == 0 {
			nibble = (raw[1+i/2] >> 4) & 0x0f
		} else {
			nibble = raw[1+i/2] & 0x0f
		}
		d := nibble ^ sign
		if d > 9 {
			return "", fmt.Errorf("invalid BCD digit at position %d", i)
		}
		digits[i] = d
	}
	intLen := 32 - scale
	i := 0
	for i < intLen && digits[i] == 0 {
		i++
	}
	b := make([]byte, 0, 1+len(digits))
	if neg {
		b = append(b, '-')
	}
	if i == intLen {
		b = append(b, '0')
	} else {
		for ; i < intLen; i++ {
			b = append(b, '0'+digits[i])
		}
	}
	if scale > 0 {
		b = append(b, '.')
		for ; i < 32; i++ {
			b = append(b, '0'+digits[i])
		}
	}
	return string(b), nil
}
