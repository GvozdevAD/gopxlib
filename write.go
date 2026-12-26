package gopxlib

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/GvozdevAD/gopxlib/internal/native"
)

// writableField checks the on-disk layout before the first write request.
func writableField(k Kind, size, scale int) bool {
	switch k {
	case KindAlpha, KindBytes:
		return size > 0
	case KindShort:
		return size == 2
	case KindLong, KindAutoInc, KindDate, KindTime:
		return size == 4
	case KindLogical:
		return size == 1
	case KindNumber, KindCurrency, KindTimestamp:
		return size == 8
	case KindBCD:
		return size == 17 && scale >= 0 && scale <= 32
	}
	return false
}

func (t *Table) checkWriteAccess() error {
	if t == nil || t.t == nil || t.t.Closed() {
		return ErrClosed
	}
	if !t.write {
		return ErrReadOnly
	}
	return nil
}

// Insert appends one record to the table: one value per field in on-disk
// order, where a nil value means NULL. The expected Go type per field
// kind is: string for Alpha, int16 for Short, int32 for Long and AutoInc,
// bool for Logical, a finite float64 for Number and Currency, a time.Time
// at midnight UTC for Date, a time.Duration of whole milliseconds in
// [0, 86_399_999] for Time, a time.Time in UTC with millisecond precision
// for Timestamp, and a []byte of exactly Field.Size for Bytes. Alpha must
// be nonempty and contain no NUL bytes. The most negative int16 and int32
// encode NULL and are rejected: the Paradox integer format stores the sign
// in the top bit of the first byte, so those values are not representable.
// Date and Timestamp require time.UTC.
//
// nil is rejected for AutoInc and Bytes: pxlib would store a generated
// counter value in an AutoInc field, and an all-zero byte slice in a
// Bytes field that reads back as a valid value, so the requested NULL
// cannot be preserved. BCD fields are rejected for any value because
// pxlib 0.6.10 writes them with a corrupted scale.
//
// An explicit AutoInc value is stored as given: it does not advance the
// header auto-increment counter (pxlib advances it only on a NULL insert,
// which this release rejects) and it is not checked for uniqueness, so it
// may duplicate an already stored value. A NULL AutoInc insert performed
// by another pxlib-based application stores counter+1, which may coincide
// with a value inserted explicitly through this library.
//
// Insert returns the record number pxlib assigned. It is not necessarily
// the previous record count: pxlib may reuse a free position, so use the
// returned number, not Count()-1 (see Rows). A record that does not fit is rejected
// with ErrInvalidValue (or ErrUndecodable for an unmapped text rune —
// including U+FFFD, which no supported page encodes) before any file is
// modified. If the inserted record cannot be confirmed
// on disk (file flush or size check fails), the call returns an error that
// satisfies errors.Is for ErrWriteFlush and the record stays pending in
// the table until Close writes it out. The same applies when pxlib reports
// an error during the insert, for example a failed file-header write
// (PX_insert_record ignores the result of its put_px_head call): the error
// carries pxlib's reason, the record's data may stay in pxlib's cache,
// and pxlib does not rewrite the file header at close, so the record may
// not be visible after a reopen.
func (t *Table) Insert(values ...any) (int, error) {
	if err := t.checkWriteAccess(); err != nil {
		return -1, fmt.Errorf("insert: %w", err)
	}
	fields, err := t.Fields()
	if err != nil {
		return -1, err
	}
	// No default fill: the caller supplies one value per field. Omitting
	// a field would guess a default the caller cannot see.
	if len(values) != len(fields) {
		return -1, fmt.Errorf("insert: got %d values, want %d (one per field in on-disk order): %w",
			len(values), len(fields), ErrInvalidValue)
	}
	vals := make([]native.InsertValue, len(fields))
	for i, v := range values {
		in, err := t.encodeInsertValue(fields[i], v)
		if err != nil {
			return -1, fmt.Errorf("insert: field %q: %w", t.names[i], err)
		}
		vals[i] = in
	}
	n, err := t.t.InsertRecord(vals)
	if err != nil {
		if errors.Is(err, native.ErrInsertFlush) {
			// The record exists but is not durable yet; keep the reason
			// and expose the flush sentinel for errors.Is.
			return -1, fmt.Errorf("insert: %w: %s", ErrWriteFlush, err)
		}
		return -1, fmt.Errorf("insert: %w", err)
	}
	return n, nil
}

// encodeInsertValue validates one value (nil for NULL) against its field
// and produces the encoded input for the C side. The returned error
// carries no field name; the caller adds it.
func (t *Table) encodeInsertValue(f Field, value any) (native.InsertValue, error) {
	if f.Kind == KindBCD {
		// pxlib 0.6.10 px_convert_data passes the field width (17) where
		// PX_put_data_bcd expects the number of decimal digits, so the
		// stored scale is always corrupted. Reject every BCD write; a
		// malformed value is still reported as an invalid value first.
		if value != nil {
			s, ok := value.(string)
			if !ok {
				return native.InsertValue{}, fmt.Errorf("got %T, want string: %w", value, ErrInvalidValue)
			}
			if err := checkBCDString(s, f.Scale); err != nil {
				return native.InsertValue{}, err
			}
		}
		return native.InsertValue{}, fmt.Errorf("BCD write is not supported in this release: %w", ErrUnsupported)
	}
	if value == nil {
		switch f.Kind {
		case KindAutoInc:
			// pxlib increments the header counter and stores the generated
			// value; the requested NULL cannot be preserved.
			return native.InsertValue{}, fmt.Errorf("nil would store a generated counter value in an AutoInc field: %w", ErrInvalidValue)
		case KindBytes:
			// pxlib leaves the field zero; it reads back as a valid all-zero
			// byte slice, so the requested NULL cannot be preserved.
			return native.InsertValue{}, fmt.Errorf("nil would store an all-zero value that reads back as a valid byte slice: %w", ErrInvalidValue)
		}
		return native.InsertValue{IsNull: true}, nil
	}
	switch f.Kind {
	case KindAlpha:
		s, ok := value.(string)
		if !ok {
			return native.InsertValue{}, fmt.Errorf("got %T, want string: %w", value, ErrInvalidValue)
		}
		if s == "" || strings.IndexByte(s, 0) >= 0 {
			return native.InsertValue{}, fmt.Errorf("text must be nonempty and contain no NUL bytes: %w", ErrInvalidValue)
		}
		b, err := t.data.encode(s)
		if err != nil {
			return native.InsertValue{}, err
		}
		if len(b) > f.Size {
			return native.InsertValue{}, fmt.Errorf("encoded string is %d bytes, field holds %d: %w", len(b), f.Size, ErrInvalidValue)
		}
		return native.InsertValue{Kind: native.ValueText, Text: b}, nil
	case KindShort:
		n, ok := value.(int16)
		if !ok {
			return native.InsertValue{}, fmt.Errorf("got %T, want int16: %w", value, ErrInvalidValue)
		}
		if n == math.MinInt16 {
			return native.InsertValue{}, fmt.Errorf("integer encodes NULL: %w", ErrInvalidValue)
		}
		return native.InsertValue{Kind: native.ValueInt, Int: int64(n)}, nil
	case KindLong, KindAutoInc:
		n, ok := value.(int32)
		if !ok {
			return native.InsertValue{}, fmt.Errorf("got %T, want int32: %w", value, ErrInvalidValue)
		}
		if n == math.MinInt32 {
			return native.InsertValue{}, fmt.Errorf("integer encodes NULL: %w", ErrInvalidValue)
		}
		return native.InsertValue{Kind: native.ValueInt, Int: int64(n)}, nil
	case KindLogical:
		b, ok := value.(bool)
		if !ok {
			return native.InsertValue{}, fmt.Errorf("got %T, want bool: %w", value, ErrInvalidValue)
		}
		if b {
			return native.InsertValue{Kind: native.ValueInt, Int: 1}, nil
		}
		return native.InsertValue{Kind: native.ValueInt}, nil
	case KindNumber, KindCurrency:
		x, ok := value.(float64)
		if !ok {
			return native.InsertValue{}, fmt.Errorf("got %T, want float64: %w", value, ErrInvalidValue)
		}
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return native.InsertValue{}, fmt.Errorf("value must be a finite number: %w", ErrInvalidValue)
		}
		return native.InsertValue{Kind: native.ValueDouble, Double: x}, nil
	case KindDate:
		d, ok := value.(time.Time)
		if !ok {
			return native.InsertValue{}, fmt.Errorf("got %T, want time.Time: %w", value, ErrInvalidValue)
		}
		if d.Location() != time.UTC || d.Hour() != 0 || d.Minute() != 0 || d.Second() != 0 || d.Nanosecond() != 0 {
			return native.InsertValue{}, fmt.Errorf("date must be midnight UTC: %w", ErrInvalidValue)
		}
		if d.Before(writeMinDay) || d.After(writeMaxDay) {
			return native.InsertValue{}, fmt.Errorf("date is outside 0001-01-01..9999-12-31: %w", ErrInvalidValue)
		}
		return native.InsertValue{Kind: native.ValueInt, Int: int64(daysSinceYear1(d))}, nil
	case KindTime:
		d, ok := value.(time.Duration)
		if !ok {
			return native.InsertValue{}, fmt.Errorf("got %T, want time.Duration: %w", value, ErrInvalidValue)
		}
		if d < 0 || d%time.Millisecond != 0 || d > maxTimeOfDay {
			return native.InsertValue{}, fmt.Errorf("time must be whole milliseconds in [0, 86_399_999]: %w", ErrInvalidValue)
		}
		return native.InsertValue{Kind: native.ValueInt, Int: int64(d / time.Millisecond)}, nil
	case KindTimestamp:
		d, ok := value.(time.Time)
		if !ok {
			return native.InsertValue{}, fmt.Errorf("got %T, want time.Time: %w", value, ErrInvalidValue)
		}
		if d.Location() != time.UTC {
			return native.InsertValue{}, fmt.Errorf("timestamp must use UTC: %w", ErrInvalidValue)
		}
		if d.Before(writeMinDay) || d.After(writeMaxStamp) {
			return native.InsertValue{}, fmt.Errorf("timestamp is outside the supported range: %w", ErrInvalidValue)
		}
		if d.Nanosecond()%int(time.Millisecond) != 0 {
			return native.InsertValue{}, fmt.Errorf("timestamp must be whole milliseconds: %w", ErrInvalidValue)
		}
		day := daysSinceYear1(d)
		ms := int64(d.Sub(time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)) / time.Millisecond)
		return native.InsertValue{Kind: native.ValueDouble, Double: float64(int64(day)*millisPerDay + ms)}, nil
	case KindBytes:
		b, ok := value.([]byte)
		if !ok {
			return native.InsertValue{}, fmt.Errorf("got %T, want []byte: %w", value, ErrInvalidValue)
		}
		if len(b) != f.Size {
			return native.InsertValue{}, fmt.Errorf("got %d bytes, field holds %d: %w", len(b), f.Size, ErrInvalidValue)
		}
		return native.InsertValue{Kind: native.ValueBytes, Bytes: b}, nil
	default:
		// Unreachable: Open with WithWrite rejects other field kinds.
		return native.InsertValue{}, fmt.Errorf("type %s cannot be written: %w", f.Kind, ErrUnsupported)
	}
}

// daysSinceYear1 returns the one-based Paradox day number of a UTC date
// (1 = 0001-01-01), the inverse of dayToDate. The count is computed from
// the calendar seconds of the date: time.Time.Sub overflows int64
// nanoseconds for dates more than about 292 years from the zero time
// (year 1), and plain /86400 rounds toward zero, so pre-1970 times are
// floored explicitly.
const daysToUnixEpoch = 719162 // 0001-01-01 .. 1969-12-31, matches AddDate

func daysSinceYear1(d time.Time) int32 {
	secs := d.Unix()
	days := secs / 86400
	if secs < 0 && secs%86400 != 0 {
		days--
	}
	number := days + daysToUnixEpoch
	return int32(number) + 1
}

// Update replaces the record at index in place: the fields named in
// changes are rewritten, and every other field of that record and every
// other record keeps its stored bytes exactly (untouched Alpha fields
// keep their padding, untouched integers and doubles round-trip
// byte-exactly, and a stored zero stays distinct from NULL). The record
// count is unchanged, and the record keeps its position.
//
// The expected Go type per field kind is the same as for Insert: string
// for Alpha, int16 for Short, int32 for Long and AutoInc, bool for
// Logical, a finite float64 for Number and Currency, a time.Time at
// midnight UTC for Date, a time.Duration of whole milliseconds in
// [0, 86_399_999] for Time, a time.Time in UTC with millisecond
// precision for Timestamp, and a []byte of exactly Field.Size for Bytes.
// A nil value sets the field to NULL; it is rejected for AutoInc (pxlib
// would store a generated counter value) and for Bytes (pxlib would
// leave an all-zero field that reads back as a valid value), and the
// most negative int16 and int32 are rejected because they encode NULL in
// the Paradox integer format.
//
// A table that has a BCD field rejects every update with ErrUnsupported,
// even a change set that does not name the BCD field: pxlib 0.6.10
// corrupts the BCD scale on write, and an update rewrites every field of
// the record.
//
// A record whose AutoInc field is NULL is rejected with ErrUnsupported:
// pxlib 0.6.10 would replace the NULL with a generated counter value and
// advance the header auto-increment counter, so neither the stored NULL
// nor the counter can be preserved (an AutoInc field that holds a value
// round-trips as given).
//
// An Alpha field of the record that holds a NUL byte with data after it
// (embedded by a foreign writer) makes the update fail with an error
// satisfying errors.Is for ErrAlphaNUL: pxlib would truncate the field
// at the first NUL on the way to the file, so the bytes after it cannot
// be preserved. Note the asymmetry: Read reports such a field with
// ErrAlphaNUL as well, while Insert never writes one.
//
// An explicit AutoInc value is stored as given: it does not advance the
// header auto-increment counter (pxlib advances it only on a NULL
// update, which this release rejects) and it is not checked for
// uniqueness, so it may duplicate an already stored value.
//
// Use errors.Is to identify errors returned by Update:
//   - ErrClosed when the table has been closed;
//   - ErrReadOnly when the table was not opened with WithWrite;
//   - ErrOutOfRange when index is outside the table;
//   - ErrInvalidValue for an empty change set, an unknown field name, a
//     wrong Go type or size, or nil for an AutoInc or Bytes field;
//   - ErrUndecodable when a text value contains a byte the selected code
//     page does not map;
//   - ErrUnsupported when the table has a BCD field, or when the record's
//     AutoInc field is NULL;
//   - ErrAlphaNUL when an Alpha field of the record holds a NUL byte
//     with data after it;
//   - ErrWriteFlush when the update was accepted but could not be
//     confirmed on disk (the file flush failed): the record then stays
//     pending in the table until Close writes it out, and a failed Close
//     reports ErrCloseFlush.
//
// A rejected update leaves the table file byte-for-byte unchanged.
func (t *Table) Update(index int, changes map[string]any) error {
	if err := t.checkWriteAccess(); err != nil {
		return fmt.Errorf("update record %d: %w", index, err)
	}
	count, err := t.Count()
	if err != nil {
		return err
	}
	if index < 0 || index >= count {
		return fmt.Errorf("update record %d of %d: %w", index, count, ErrOutOfRange)
	}
	if len(changes) == 0 {
		return fmt.Errorf("update record %d: no changes given: %w", index, ErrInvalidValue)
	}
	fields, err := t.Fields()
	if err != nil {
		return err
	}
	pos := make(map[string]int, len(fields))
	for i, name := range t.names {
		if _, ok := pos[name]; !ok {
			pos[name] = i
		}
	}
	hasBCD := false
	for _, f := range fields {
		if f.Kind == KindBCD {
			hasBCD = true
			break
		}
	}
	vals := make([]native.InsertValue, len(fields))
	for name, value := range changes {
		i, ok := pos[name]
		if !ok {
			return fmt.Errorf("update record %d: unknown field %q: %w", index, name, ErrInvalidValue)
		}
		if hasBCD {
			// An update rewrites every field of the record, and pxlib
			// 0.6.10 corrupts the BCD scale on write, so a table with a
			// BCD field is rejected for any change set, even one that does
			// not name the BCD field.
			return fmt.Errorf("update record %d: field %q: the table has a BCD field, which is not supported for update: %w", index, name, ErrUnsupported)
		}
		in, err := t.encodeInsertValue(fields[i], value)
		if err != nil {
			return fmt.Errorf("update record %d: field %q: %w", index, name, err)
		}
		vals[i] = in
	}
	for i, name := range t.names {
		if _, set := changes[name]; !set {
			vals[i] = native.InsertValue{Kind: native.ValueKeep}
		}
	}
	if err := t.t.UpdateRecord(index, vals); err != nil {
		if errors.Is(err, native.ErrUpdateFlush) {
			// The record exists but is not durable yet; keep the reason
			// and expose the flush sentinel for errors.Is.
			return fmt.Errorf("update record %d: %w: %s", index, ErrWriteFlush, err)
		}
		return fmt.Errorf("update record %d: %w", index, err)
	}
	return nil
}

// Delete removes the record at index: the record disappears and the
// records after it shift one position to the left (the record that was at
// index+1 is now at index), so use the new position, not the old one. The
// record count is decremented by one.
//
// Unlike Insert and Update, Delete takes no values and rewrites no field:
// pxlib shifts the raw record bytes, so a table with a BCD field can be
// deleted from and the other records keep their exact stored bytes.
//
// Use errors.Is to identify errors returned by Delete:
//   - ErrClosed when the table has been closed;
//   - ErrReadOnly when the table was not opened with WithWrite;
//   - ErrOutOfRange when index is outside the table (an empty table has
//     no record 0, so Delete(0) on it fails);
//   - ErrUnsupported when deleting would leave the record's data block
//     empty: pxlib 0.6.10 corrupts the block header in that case
//     (addDataSize = -recordsize), so the delete is rejected before the
//     file is touched and the table stays fully usable;
//   - ErrWriteFlush when the delete was accepted but could not be
//     confirmed on disk (the file flush failed): the delete then stays
//     pending in the table until Close writes it out, and a failed Close
//     reports ErrCloseFlush.
//
// The delete is not a transaction: a failure in the middle of the block
// repack or the header rewrite leaves the table file in a mixed state, and
// a repeat of the call on the same file is not promised. Deleting does not
// shrink the file: pxlib keeps the data block, and a later insert may
// reuse the freed space (see Rows).
//
// A rejected delete (an index outside the table) leaves the table file
// byte-for-byte unchanged.
func (t *Table) Delete(index int) error {
	if err := t.checkWriteAccess(); err != nil {
		return fmt.Errorf("delete record %d: %w", index, err)
	}
	count, err := t.Count()
	if err != nil {
		return err
	}
	if index < 0 || index >= count {
		return fmt.Errorf("delete record %d of %d: %w", index, count, ErrOutOfRange)
	}
	if err := t.t.DeleteRecord(index); err != nil {
		if errors.Is(err, native.ErrDeleteFlush) {
			// The record is gone in pxlib's view but not durable yet;
			// keep the reason and expose the flush sentinel for
			// errors.Is.
			return fmt.Errorf("delete record %d: %w: %s", index, ErrWriteFlush, err)
		}
		return fmt.Errorf("delete record %d: %w", index, err)
	}
	return nil
}

// The supported write range mirrors the read range of this release:
// proleptic Gregorian years 0001-01-01 through 9999-12-31, whole
// milliseconds, UTC.
var (
	writeMinDay   = time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)
	writeMaxDay   = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
	writeMaxStamp = time.Date(9999, 12, 31, 23, 59, 59, 999_000_000, time.UTC)
	maxTimeOfDay  = 86_399_999 * time.Millisecond
)

// checkBCDString validates a decimal string for a BCD field: an optional
// leading '-', decimal digits, and exactly scale digits after one decimal
// point. Paradox stores at most 32 digits.
func checkBCDString(s string, scale int) error {
	if scale < 0 || scale > 32 {
		return fmt.Errorf("field scale %d is outside 0..32: %w", scale, ErrInvalidValue)
	}
	body := strings.TrimPrefix(s, "-")
	if body == "" {
		return fmt.Errorf("empty BCD value: %w", ErrInvalidValue)
	}
	intPart, fracPart, dot := strings.Cut(body, ".")
	if dot && scale == 0 {
		return fmt.Errorf("scale-zero BCD must be an integer: %w", ErrInvalidValue)
	}
	if intPart == "" || !allDigits(intPart) || !allDigits(fracPart) {
		return fmt.Errorf("value is not a plain decimal number: %w", ErrInvalidValue)
	}
	if len(fracPart) != scale {
		return fmt.Errorf("has %d fractional digits, field scale is %d: %w", len(fracPart), scale, ErrInvalidValue)
	}
	// At scale 32, decodeBCD supplies the required zero before the point.
	if scale == 32 && intPart == "0" {
		return nil
	}
	if total := len(intPart) + len(fracPart); total > 32 {
		return fmt.Errorf("has %d digits, BCD holds 32: %w", total, ErrInvalidValue)
	}
	return nil
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
