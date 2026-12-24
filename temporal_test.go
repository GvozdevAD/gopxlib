package gopxlib_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/GvozdevAD/gopxlib"
)

// Expected values are calendar literals, independent of the on-disk epoch.
// DAY, CLOCK and STAMP are independent columns, including their NULL states.
func temporalUTC(y int, m time.Month, d, h, min, s, ms int) time.Time {
	return time.Date(y, m, d, h, min, s, ms*1_000_000, time.UTC)
}

var temporalCases = []struct {
	id                int32
	day, clock, stamp any
}{
	{42, temporalUTC(2000, 2, 29, 0, 0, 0, 0), 24*time.Hour - time.Millisecond, temporalUTC(2000, 2, 29, 23, 59, 59, 999)},
	{7, temporalUTC(2000, 3, 1, 0, 0, 0, 0), time.Duration(0), temporalUTC(2000, 3, 1, 0, 0, 0, 0)},
	{-12, nil, nil, nil},
	{22, temporalUTC(1900, 2, 28, 0, 0, 0, 0), 12*time.Hour + 34*time.Minute + 56*time.Second + 789*time.Millisecond, temporalUTC(1970, 1, 1, 0, 0, 0, 1)},
	{93, temporalUTC(1900, 3, 1, 0, 0, 0, 0), time.Millisecond, temporalUTC(1969, 12, 31, 23, 59, 59, 999)},
	{1, time.Time{}, time.Duration(0), time.Time{}},
	{99, temporalUTC(9999, 12, 31, 0, 0, 0, 0), 24*time.Hour - time.Millisecond, temporalUTC(9999, 12, 31, 23, 59, 59, 999)},
	{-9, nil, time.Duration(0), temporalUTC(2024, 3, 10, 2, 30, 0, 123)},
	{3, temporalUTC(1970, 1, 1, 0, 0, 0, 0), nil, temporalUTC(1970, 1, 1, 0, 0, 0, 0)},
	{34, temporalUTC(1969, 12, 31, 0, 0, 0, 0), time.Millisecond, nil},
}

func TestTemporalSchema(t *testing.T) {
	tbl := openFixture(t, "temporal.db")
	got, err := tbl.Fields()
	if err != nil {
		t.Fatal(err)
	}
	want := []gopxlib.Field{
		{Name: "DAY", Kind: gopxlib.KindDate, RawType: 0x02, Size: 4},
		{Name: "CLOCK", Kind: gopxlib.KindTime, RawType: 0x14, Size: 4},
		{Name: "STAMP", Kind: gopxlib.KindTimestamp, RawType: 0x15, Size: 8},
		{Name: "ID", Kind: gopxlib.KindLong, RawType: 0x04, Size: 4},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Fields = %+v, want %+v", got, want)
	}
	if n, err := tbl.Count(); err != nil || n != len(temporalCases) {
		t.Fatalf("Count = (%d, %v), want (%d, nil)", n, err, len(temporalCases))
	}
}

func checkTemporalRow(t *testing.T, r gopxlib.Row, i int) {
	t.Helper()
	w := temporalCases[i]
	for _, field := range []struct {
		name  string
		value any
	}{
		{"DAY", w.day}, {"CLOCK", w.clock}, {"STAMP", w.stamp}, {"ID", w.id},
	} {
		got, ok := r.Get(field.name)
		if !ok || !reflect.DeepEqual(got, field.value) {
			t.Errorf("row %d %s = (%#v [%T], %v), want (%#v [%T], true)", i, field.name, got, got, ok, field.value, field.value)
		}
		if v, isTime := got.(time.Time); isTime && v.Location() != time.UTC {
			t.Errorf("row %d %s location = %v, want time.UTC", i, field.name, v.Location())
		}
	}
	if got, ok := r.Get("UNKNOWN"); ok || got != nil {
		t.Errorf("row %d UNKNOWN = (%#v, %v), want (nil, false)", i, got, ok)
	}
}

func TestTemporalReadExactValues(t *testing.T) {
	tbl := openFixture(t, "temporal.db")
	for i := range temporalCases {
		checkTemporalRow(t, getRow(t, tbl, i), i)
	}
}

func TestTemporalRowsSurviveClose(t *testing.T) {
	tbl := openFixture(t, "temporal.db")
	var rows []gopxlib.Row
	for row, err := range tbl.Rows() {
		if err != nil {
			t.Fatalf("row %d: %v", len(rows), err)
		}
		if len(rows) >= len(temporalCases) {
			t.Fatal("unexpected extra row")
		}
		rows = append(rows, row)
	}
	if len(rows) != len(temporalCases) {
		t.Fatalf("Rows returned %d records, want %d", len(rows), len(temporalCases))
	}
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	for i, row := range rows {
		checkTemporalRow(t, row, i)
	}
}

// Change just one cell in the second record of a private fixture copy.
// A stored integer zero has the sign bit set. An all-zero field is NULL.
func TestTemporalInvalidValueStopsRows(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		value       float64
	}{
		{"zero_day", "DAY", 0},
		{"negative_day", "DAY", -1},
		{"year_10000", "DAY", 3652060},
		{"large_day", "DAY", math.MaxInt32},
		{"before_midnight", "CLOCK", -1},
		{"hour_24", "CLOCK", 86400000},
		{"zero_timestamp", "STAMP", 0},
		{"before_first_day", "STAMP", 86399999},
		{"negative_timestamp", "STAMP", -1},
		{"next_year", "STAMP", 315537984000000},
		{"fractional_millisecond", "STAMP", 63087552000000.5},
		{"not_a_number", "STAMP", math.NaN()},
		{"positive_infinity", "STAMP", math.Inf(1)},
		{"negative_infinity", "STAMP", math.Inf(-1)},
		{"too_large_to_cast", "STAMP", math.MaxFloat64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := readFile(t, "testdata/temporal.db")
			layout := []byte{0x02, 4, 0x14, 4, 0x15, 8, 0x04, 4}
			if len(b) != 4096 || binary.LittleEndian.Uint16(b[:2]) != 20 ||
				binary.LittleEndian.Uint16(b[2:4]) != 2048 || binary.LittleEndian.Uint32(b[6:10]) != 10 ||
				!bytes.Equal(b[0x78:0x80], layout) {
				t.Fatal("unexpected temporal.db layout")
			}
			const second = 2048 + 6 + 20
			r := b[second : second+20]
			switch tc.field {
			case "DAY", "CLOCK":
				off := 0
				if tc.field == "CLOCK" {
					off = 4
				}
				binary.BigEndian.PutUint32(r[off:off+4], uint32(int32(tc.value))^(1<<31))
			case "STAMP":
				bits := math.Float64bits(tc.value)
				if math.Signbit(tc.value) {
					bits = ^bits
				} else {
					bits |= 1 << 63
				}
				binary.BigEndian.PutUint64(r[8:16], bits)
			default:
				t.Fatal("unknown test field")
			}
			tbl, err := gopxlib.Open(writeCopy(t, b))
			if err != nil {
				t.Fatal(err)
			}
			defer tbl.Close()
			checkTemporalRow(t, getRow(t, tbl, 0), 0)
			checkError := func(err error) {
				t.Helper()
				if err == nil || errors.Is(err, gopxlib.ErrUnsupported) || errors.Is(err, gopxlib.ErrOutOfRange) {
					t.Fatalf("row 1 field %s: got %v, want a value error", tc.field, err)
				}
				// Require the field name and the record index without pinning the full message.
				tokens := strings.FieldsFunc(err.Error(), func(r rune) bool { return r < '0' || r > '9' })
				if !strings.Contains(err.Error(), tc.field) || !slices.Contains(tokens, "1") {
					t.Fatalf("error %q lacks record index 1 or field %s", err, tc.field)
				}
			}
			_, err = tbl.Read(1)
			checkError(err)
			seen := 0
			for row, readErr := range tbl.Rows() {
				switch seen {
				case 0:
					if readErr != nil {
						t.Fatalf("row 0: %v", readErr)
					}
					checkTemporalRow(t, row, 0)
				case 1:
					checkError(readErr)
				default:
					t.Fatal("Rows continued past a value error")
				}
				seen++
			}
			if seen != 2 {
				t.Fatalf("got %d yields, want one row and one error", seen)
			}
			checkTemporalRow(t, getRow(t, tbl, 3), 3)
		})
	}
}
