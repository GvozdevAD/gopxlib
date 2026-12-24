package gopxlib_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// Offsets apply only to the generated amounts.db in these tests.
const (
	amountFirst = 2048 + 6
	amountWidth = 53
	amountExact = 17
	amountWhole = 34
)

func amountBytesForBCD(t *testing.T) []byte {
	t.Helper()
	raw := readFile(t, "testdata/amounts.db")
	layout := []byte{4, 4, 5, 8, 0x18, 5, 0x17, 4, 0x17, 0, 0x18, 2}
	if len(raw) != 4096 || binary.LittleEndian.Uint16(raw[:2]) != amountWidth ||
		binary.LittleEndian.Uint16(raw[2:4]) != 2048 ||
		binary.LittleEndian.Uint32(raw[6:10]) != 5 ||
		!bytes.Equal(raw[0x78:0x84], layout) {
		t.Fatal("unexpected amounts.db layout")
	}
	return raw
}

// PX_get_data_bcd in pxlib 0.6.10 checks the first byte before reading
// the scale or digits. An all-zero fixture cannot distinguish that rule
// from testing the first four bytes.
func TestAmountsBCDNullMarker(t *testing.T) {
	for _, tc := range []struct {
		name   string
		offset int
		zero   string
	}{
		{"EXACT", amountExact, "0.0000"},
		{"WHOLE", amountWhole, "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := amountBytesForBCD(t)
			start := amountFirst + 2*amountWidth + tc.offset
			if !bytes.Equal(raw[start:start+17], make([]byte, 17)) {
				t.Fatalf("expected a zero-filled NULL in row 2 field %s", tc.name)
			}
			raw[start+1] = 0x12
			tbl, err := gopxlib.Open(writeCopy(t, raw))
			if err != nil {
				t.Fatal(err)
			}
			defer tbl.Close()

			if v, ok := getRow(t, tbl, 2).Get(tc.name); !ok || v != nil {
				t.Fatalf("Read(2) %s = (%#v, %v), want (nil, true)", tc.name, v, ok)
			}
			if v, ok := getRow(t, tbl, 1).Get(tc.name); !ok || v != tc.zero {
				t.Fatalf("Read(1) %s = (%#v, %v), want (%q, true)", tc.name, v, ok, tc.zero)
			}
			seen := 0
			for row, err := range tbl.Rows() {
				if err != nil {
					t.Fatalf("Rows at %d: %v", seen, err)
				}
				if seen == 2 {
					if v, ok := row.Get(tc.name); !ok || v != nil {
						t.Fatalf("Rows at 2: %s = (%#v, %v), want (nil, true)", tc.name, v, ok)
					}
				}
				seen++
			}
			if seen != 5 {
				t.Fatalf("Rows returned %d records, want 5", seen)
			}
		})
	}
}

// An odd scale puts the decimal point between the two digits of one byte.
// Change the field scale and each non-NULL cell without changing its digits.
func TestAmountsBCDOddScale(t *testing.T) {
	raw := amountBytesForBCD(t)
	raw[0x7f] = 3
	want := [...]any{"-1234.500", "0.000", nil, "12345678901234567890123456789.012", "-0.001"}
	for i, marker := range [...]byte{0x44, 0xc4, 0, 0xc4, 0x44} {
		start := amountFirst + i*amountWidth + amountExact
		if raw[start] != marker {
			t.Fatalf("row %d: unexpected EXACT header %#x", i, raw[start])
		}
		if marker != 0 {
			raw[start] = marker&0xc0 | 3
		}
	}
	tbl, err := gopxlib.Open(writeCopy(t, raw))
	if err != nil {
		t.Fatal(err)
	}
	defer tbl.Close()

	fields, err := tbl.Fields()
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != 6 || fields[3].Name != "EXACT" || fields[3].Scale != 3 ||
		fields[3].Size != 17 || fields[4].Name != "WHOLE" || fields[4].Scale != 0 {
		t.Fatalf("unexpected schema for scale 3: %+v", fields)
	}
	for i, expected := range want {
		if v, ok := getRow(t, tbl, i).Get("EXACT"); !ok || v != expected {
			t.Errorf("Read(%d) EXACT = (%#v, %v), want (%#v, true)", i, v, ok, expected)
		}
	}
}

// Scale 1 is the other odd scale: the decimal point still falls between the
// two digits of one byte, so it exercises the same nibble decoding as scale 3
// but at a different position. Digits are unchanged; only the scale is lowered
// to 1, which changes the numeric value (same rule as the scale-3 test).
func TestAmountsBCDScale1(t *testing.T) {
	raw := amountBytesForBCD(t)
	raw[0x7f] = 1
	want := [...]any{"-123450.0", "0.0", nil, "1234567890123456789012345678901.2", "-0.1"}
	for i, marker := range [...]byte{0x44, 0xc4, 0, 0xc4, 0x44} {
		start := amountFirst + i*amountWidth + amountExact
		if raw[start] != marker {
			t.Fatalf("row %d: unexpected EXACT header %#x", i, raw[start])
		}
		if marker != 0 {
			raw[start] = marker&0xc0 | 1
		}
	}
	tbl, err := gopxlib.Open(writeCopy(t, raw))
	if err != nil {
		t.Fatal(err)
	}
	defer tbl.Close()

	fields, err := tbl.Fields()
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != 6 || fields[3].Name != "EXACT" || fields[3].Scale != 1 ||
		fields[3].Size != 17 || fields[4].Name != "WHOLE" || fields[4].Scale != 0 {
		t.Fatalf("unexpected schema for scale 1: %+v", fields)
	}
	for i, expected := range want {
		if v, ok := getRow(t, tbl, i).Get("EXACT"); !ok || v != expected {
			t.Errorf("Read(%d) EXACT = (%#v, %v), want (%#v, true)", i, v, ok, expected)
		}
	}
}
