package gopxlib_test

import (
	"encoding/binary"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// Expected values are independent of the production decoder. Decimal strings
// retain the column's exact scale. Fixed-width Bytes always include every byte.
type amountRecord struct {
	id           int32
	price        any
	data         []byte
	exact, whole any
	tail         []byte
}

var amountRecords = []amountRecord{
	{13, -42.125, []byte{0, 0x41, 0, 0x42, 0xff}, "-123.4500", "42", []byte{0, 0x7f}},
	{87, 0.0, []byte{0x78, 0, 0x79, 0x80, 0}, "0.0000", "0", []byte{0x7f, 1}},
	{-42, nil, []byte{0, 0, 0, 0, 0}, nil, nil, []byte{0xaa, 0}},
	{50, 0.0001, []byte{0xff, 0xfe, 0, 0, 1}, "1234567890123456789012345678.9012", "-97", []byte{0, 0}},
	{21, 123.4567, []byte{0x41, 0x42, 0x43, 0, 0x80}, "-0.0001", "9007199254740993", []byte{0x55, 0xaa}},
}

func TestAmountsSchemaPreservesWidthAndScale(t *testing.T) {
	tbl := openFixture(t, "amounts.db")
	got, err := tbl.Fields()
	if err != nil {
		t.Fatal(err)
	}
	want := []gopxlib.Field{
		{Name: "ID", Kind: gopxlib.KindLong, RawType: 0x04, Size: 4},
		{Name: "PRICE", Kind: gopxlib.KindCurrency, RawType: 0x05, Size: 8},
		{Name: "DATA", Kind: gopxlib.KindBytes, RawType: 0x18, Size: 5},
		{Name: "EXACT", Kind: gopxlib.KindBCD, RawType: 0x17, Size: 17, Scale: 4},
		{Name: "WHOLE", Kind: gopxlib.KindBCD, RawType: 0x17, Size: 17, Scale: 0},
		{Name: "TAIL", Kind: gopxlib.KindBytes, RawType: 0x18, Size: 2},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Fields = %v, want %v", got, want)
	}
	if n, err := tbl.Count(); err != nil || n != len(amountRecords) {
		t.Fatalf("Count = (%d, %v), want (%d, nil)", n, err, len(amountRecords))
	}
}

func checkAmountRecord(t *testing.T, row gopxlib.Row, index int) {
	t.Helper()
	w := amountRecords[index]
	for _, field := range []struct {
		name  string
		value any
	}{
		{"ID", w.id}, {"PRICE", w.price}, {"DATA", w.data}, {"EXACT", w.exact}, {"WHOLE", w.whole}, {"TAIL", w.tail},
	} {
		v, ok := row.Get(field.name)
		if !ok || !reflect.DeepEqual(v, field.value) {
			t.Errorf("row %d %s = (%#v [%T], %v), want (%#v [%T], true)", index, field.name, v, v, ok, field.value, field.value)
		}
	}
}

func TestAmountsReadKeepsNullZeroScaleAndBinaryData(t *testing.T) {
	tbl := openFixture(t, "amounts.db")
	for i := range amountRecords {
		checkAmountRecord(t, getRow(t, tbl, i), i)
	}
}

func TestAmountsRowsRetainValuesAfterClose(t *testing.T) {
	tbl := openFixture(t, "amounts.db")
	var rows []gopxlib.Row
	for row, err := range tbl.Rows() {
		if err != nil {
			t.Fatalf("row %d: %v", len(rows), err)
		}
		if len(rows) >= len(amountRecords) {
			t.Fatal("unexpected extra row")
		}
		rows = append(rows, row)
	}
	if len(rows) != len(amountRecords) {
		t.Fatalf("got %d rows, want %d", len(rows), len(amountRecords))
	}
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	for i, r := range rows {
		checkAmountRecord(t, r, i)
	}
}

func TestAmountsGetReturnsIndependentBytes(t *testing.T) {
	tbl := openFixture(t, "amounts.db")
	row := getRow(t, tbl, 0)
	snapshot := row
	v, ok := row.Get("DATA")
	b, isBytes := v.([]byte)
	if !ok || !isBytes || !slices.Equal(b, amountRecords[0].data) {
		t.Fatalf("first DATA = (%#v, %v), want %x", v, ok, amountRecords[0].data)
	}
	b[0] = 0xfe
	b[len(b)-1] = 0x12
	checkAmountRecord(t, row, 0)
	checkAmountRecord(t, snapshot, 0)
	checkAmountRecord(t, getRow(t, tbl, 1), 1)
	checkAmountRecord(t, getRow(t, tbl, 0), 0)
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(b, []byte{0xfe, 0x41, 0, 0x42, 0x12}) {
		t.Fatalf("caller-owned bytes changed: %x", b)
	}
	checkAmountRecord(t, snapshot, 0)
}

// A zero-length Bytes field must decode to an empty (non-nil) []byte on every
// access without panicking, and must not disturb the other fields. The fixture
// has no such column, so shrink TAIL from 2 to 0 bytes in an isolated copy.
// (pxlib keeps the 53-byte record size; the two trailing bytes become padding.)
func TestAmountsZeroLengthBytes(t *testing.T) {
	raw := readFile(t, "testdata/amounts.db")
	if len(raw) != 4096 || binary.LittleEndian.Uint16(raw[:2]) != 53 || raw[0x83] != 2 {
		t.Fatal("unexpected amounts.db layout")
	}
	raw[0x83] = 0 // TAIL size 2 -> 0
	tbl, err := gopxlib.Open(writeCopy(t, raw))
	if err != nil {
		t.Fatal(err)
	}
	defer tbl.Close()

	fields, err := tbl.Fields()
	if err != nil {
		t.Fatal(err)
	}
	if fields[5].Name != "TAIL" || fields[5].Kind != gopxlib.KindBytes || fields[5].Size != 0 {
		t.Fatalf("TAIL field = %+v, want zero-length Bytes", fields[5])
	}

	for i, w := range amountRecords {
		row := getRow(t, tbl, i)
		for _, f := range []struct {
			name  string
			value any
		}{
			{"ID", w.id}, {"PRICE", w.price}, {"DATA", w.data}, {"EXACT", w.exact}, {"WHOLE", w.whole},
		} {
			v, ok := row.Get(f.name)
			if !ok || !reflect.DeepEqual(v, f.value) {
				t.Errorf("row %d %s = (%#v, %v), want (%#v, true)", i, f.name, v, ok, f.value)
			}
		}
		if v, ok := row.Get("TAIL"); !ok || len(v.([]byte)) != 0 {
			t.Errorf("row %d TAIL = (%#v, %v), want empty []byte, true", i, v, ok)
		}
	}
}

// Edit only row 1 in an isolated copy of the known amounts.db fixture.
// Its first row remains valid. No arbitrary table offsets are used by the reader.
func TestAmountsInvalidBCDStopsIteration(t *testing.T) {
	for _, tc := range []struct {
		name        string
		offset      int
		replacement byte
	}{
		{"scale_mismatch", 0, 0xc3}, {"invalid_digit", 16, 0x0a},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := readFile(t, "testdata/amounts.db")
			const cell = 2048 + 6 + 53 + 17
			if len(raw) != 4096 || binary.LittleEndian.Uint16(raw[:2]) != 53 ||
				binary.LittleEndian.Uint16(raw[2:4]) != 2048 || raw[0x7e] != 0x17 ||
				raw[0x7f] != 4 || raw[cell] != 0xc4 || raw[cell+16] != 0 {
				t.Fatal("unexpected amounts.db layout")
			}
			raw[cell+tc.offset] = tc.replacement
			tbl, err := gopxlib.Open(writeCopy(t, raw))
			if err != nil {
				t.Fatal(err)
			}
			defer tbl.Close()
			checkAmountRecord(t, getRow(t, tbl, 0), 0)
			if _, err := tbl.Read(1); err == nil || errors.Is(err, gopxlib.ErrUnsupported) {
				t.Fatalf("Read(1) error = %v, want a BCD data error", err)
			}
			seen := 0
			for row, err := range tbl.Rows() {
				switch seen {
				case 0:
					if err != nil {
						t.Fatalf("row 0: %v", err)
					}
					checkAmountRecord(t, row, 0)
				case 1:
					if err == nil || errors.Is(err, gopxlib.ErrUnsupported) {
						t.Fatalf("row 1 error = %v, want a BCD data error", err)
					}
				default:
					t.Fatal("iterator continued past a BCD error")
				}
				seen++
			}
			if seen != 2 {
				t.Fatalf("got %d yields, want one row and one error", seen)
			}
			checkAmountRecord(t, getRow(t, tbl, 2), 2)
		})
	}
}
