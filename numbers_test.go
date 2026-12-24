package gopxlib_test

import (
	"errors"
	"math"
	"reflect"
	"testing"

	gopxlib "github.com/GvozdevAD/gopxlib"
)

// numbersDB is the S06a fixture: five fields that sit next to each other in
// one 19-byte record, so a wrong field offset reads a neighbour's bytes.
//
//	On-disk field order: S (Short), L (Long), A (AutoInc), F (Logical), N (Number).
//
//	Record 0:  S=0        L=0              A=17   F=false N=0.0
//	Record 1:  S=NULL     L=NULL           A=NULL F=NULL  N=NULL
//	Record 2:  S=-13      L=-42            A=42   F=true  N=-13.25
//	Record 3:  S=-32767   L=-2147483647    A=99   F=true  N=1+2^-32
//	Record 4:  S=32767    L=2147483647     A=3    F=false N=0.123456789
//
// The AutoInc values 17/42/99/3 are arbitrary stored values that are not the
// row number (1..5 or 0..4), so substituting the row index for the value is
// caught. Record 3's Number is 0x1.00000001p0, which does not survive a
// conversion through float32, so a float32 round-trip is caught.

// wantRec is one expected record, with nil marking a NULL field.
type wantRec struct {
	s any // int16 or nil
	l any // int32 or nil
	a any // int32 or nil
	f any // bool  or nil
	n any // float64 or nil
}

var numbersRecords = []wantRec{
	{int16(0), int32(0), int32(17), false, 0.0},
	{nil, nil, nil, nil, nil},
	{int16(-13), int32(-42), int32(42), true, -13.25},
	{int16(-32767), int32(-2147483647), int32(99), true, 0x1.00000001p0},
	{int16(32767), int32(2147483647), int32(3), false, 0.123456789},
}

// fieldVal reads a named field and requires the exact Go value (type and
// magnitude). reflect.DeepEqual distinguishes int16 from int32 and a present
// bool from nil, so a wrong Go type fails here.
func fieldVal(t *testing.T, row gopxlib.Row, name string, want any) {
	t.Helper()
	v, ok := row.Get(name)
	if !ok {
		t.Fatalf("field %q is not part of the row", name)
	}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("field %q: got %T(%v), want %T(%v)", name, v, v, want, want)
	}
}

// checkRecord verifies every field of one record against an expected value.
func checkRecord(t *testing.T, tbl *gopxlib.Table, index int, w wantRec) {
	t.Helper()
	row := getRow(t, tbl, index)
	fieldVal(t, row, "S", w.s)
	fieldVal(t, row, "L", w.l)
	fieldVal(t, row, "A", w.a)
	fieldVal(t, row, "F", w.f)
	fieldVal(t, row, "N", w.n)
}

// TestNumbersReadDecodesEveryFieldWithExactTypeAndValue reads all five
// records through Read and Row.Get and compares each field to its expected
// Go value and type. Swapping two adjacent fields, returning the wrong Go
// integer width, or misreading NULL as a value must fail here.
func TestNumbersReadDecodesEveryFieldWithExactTypeAndValue(t *testing.T) {
	tbl := openFixture(t, "numbers.db")
	for index, w := range numbersRecords {
		checkRecord(t, tbl, index, w)
	}
}

// TestNumbersDistinguishesNullZeroAndFalse pins the three-way split that the
// pxlib status code carries: a present zero, a present false, and a NULL all
// decode to different Go results. Treating 0 as NULL, false as NULL, or NULL
// as 0 must fail here.
func TestNumbersDistinguishesNullZeroAndFalse(t *testing.T) {
	tbl := openFixture(t, "numbers.db")

	zero := getRow(t, tbl, 0)
	s, ok := zero.Get("S")
	if !ok || s != int16(0) {
		t.Fatalf("record 0 S: got %T(%v) ok=%v, want int16(0) present", s, s, ok)
	}
	f, ok := zero.Get("F")
	if !ok || f != false {
		t.Fatalf("record 0 F: got %T(%v) ok=%v, want false present", f, f, ok)
	}
	n, ok := zero.Get("N")
	if !ok || n != 0.0 {
		t.Fatalf("record 0 N: got %T(%v) ok=%v, want 0.0 present", n, n, ok)
	}

	null := getRow(t, tbl, 1)
	for _, name := range []string{"S", "L", "A", "F", "N"} {
		v, ok := null.Get(name)
		if !ok || v != nil {
			t.Fatalf("record 1 %s: got %T(%v) ok=%v, want (nil, true)", name, v, v, ok)
		}
	}

	if v, ok := null.Get("NOPE"); ok || v != nil {
		t.Fatalf("Get(NOPE): got %T(%v) ok=%v, want (nil, false)", v, v, ok)
	}
}

// TestNumbersAutoIncIsTheStoredValue proves AutoInc returns the stored
// integer, not the row number. The fixture's A values (17, 42, 99, 3) are
// chosen to differ from every row index.
func TestNumbersAutoIncIsTheStoredValue(t *testing.T) {
	tbl := openFixture(t, "numbers.db")
	for index, w := range numbersRecords {
		if w.a == nil {
			continue
		}
		row := getRow(t, tbl, index)
		a, ok := row.Get("A")
		if !ok {
			t.Fatalf("record %d A missing", index)
		}
		got, isInt := a.(int32)
		if !isInt {
			t.Fatalf("record %d A: got %T, want int32", index, a)
		}
		want := w.a.(int32)
		if got != want {
			t.Fatalf("record %d A: got %d, want %d (row index is %d)", index, got, want, index)
		}
		// Explicitly rule out the two obvious row-number substitutions.
		if got == int32(index) || got == int32(index+1) {
			t.Fatalf("record %d A: got %d equals a row number, want stored %d", index, got, want)
		}
	}
}

// TestNumbersFloat64Precision proves the Number field is decoded as float64
// and that a value losing a low bit under float32 still arrives exact. Record
// 3's N is 0x1.00000001p0 = 1 + 2^-32: its exact bit pattern is checked, and
// the value must differ from what a float32 round-trip would produce.
func TestNumbersFloat64Precision(t *testing.T) {
	tbl := openFixture(t, "numbers.db")
	row := getRow(t, tbl, 3)
	n, ok := row.Get("N")
	if !ok {
		t.Fatal("record 3 N missing")
	}
	v, isFloat := n.(float64)
	if !isFloat {
		t.Fatalf("record 3 N: got %T, want float64", n)
	}
	want := 0x1.00000001p0 // 1 + 2^-32
	if math.Float64bits(v) != math.Float64bits(want) {
		t.Fatalf("record 3 N: got bits 0x%016X, want 0x%016X", math.Float64bits(v), math.Float64bits(want))
	}
	// A float32 holds this as exactly 1.0, so the two must differ.
	if v == float64(float32(v)) {
		t.Fatalf("record 3 N: %v survives a float32 round-trip; the fixture value must not", v)
	}
	if float64(float32(v)) != 1.0 {
		t.Fatalf("sanity: float32(%v) = %v, expected 1.0", v, float64(float32(v)))
	}
}

// TestNumbersRowsVisitsAllRecordsInOrder reads the table through Rows and
// checks that the five records arrive in file order with the correct values.
func TestNumbersRowsVisitsAllRecordsInOrder(t *testing.T) {
	tbl := openFixture(t, "numbers.db")
	var seen []wantRec
	err := iterateRows(t, tbl, func(row gopxlib.Row) bool {
		seen = append(seen, wantRec{
			s: numericOrNil(t, row, "S", int16(0)),
			l: numericOrNil(t, row, "L", int32(0)),
			a: numericOrNil(t, row, "A", int32(0)),
			f: numericOrNil(t, row, "F", false),
			n: numericOrNil(t, row, "N", 0.0),
		})
		return true
	})
	if err != nil {
		t.Fatalf("iterate rows: %v", err)
	}
	if len(seen) != len(numbersRecords) {
		t.Fatalf("rows: got %d records, want %d", len(seen), len(numbersRecords))
	}
	for i := range seen {
		if !reflect.DeepEqual(seen[i], numbersRecords[i]) {
			t.Fatalf("row %d: got %+v, want %+v", i, seen[i], numbersRecords[i])
		}
	}
}

// numericOrNil reads a field and normalises its present value to the expected
// concrete type, or nil for a NULL. Used only by the Rows test to rebuild a
// comparable wantRec.
func numericOrNil(t *testing.T, row gopxlib.Row, name string, probe any) any {
	t.Helper()
	v, ok := row.Get(name)
	if !ok || v == nil {
		return nil
	}
	switch probe.(type) {
	case int16:
		if x, is := v.(int16); is {
			return x
		}
	case int32:
		if x, is := v.(int32); is {
			return x
		}
	case bool:
		if x, is := v.(bool); is {
			return x
		}
	case float64:
		if x, is := v.(float64); is {
			return x
		}
	}
	t.Fatalf("field %q: unexpected type %T", name, v)
	return nil
}

// iterateRows ranges over Rows and reports the first error, if any.
func iterateRows(t *testing.T, tbl *gopxlib.Table, fn func(gopxlib.Row) bool) error {
	t.Helper()
	var firstErr error
	for row, err := range tbl.Rows() {
		if err != nil {
			firstErr = err
			break
		}
		if !fn(row) {
			break
		}
	}
	return firstErr
}

// TestNumbersRowSurvivesClose reads a record, closes the table, and still
// reads the numeric values. The Row must be a snapshot that owns its values.
func TestNumbersRowSurvivesClose(t *testing.T) {
	tbl, err := gopxlib.Open("testdata/numbers.db")
	if err != nil {
		t.Fatal(err)
	}
	row := getRow(t, tbl, 2)
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	fieldVal(t, row, "S", int16(-13))
	fieldVal(t, row, "L", int32(-42))
	fieldVal(t, row, "A", int32(42))
	fieldVal(t, row, "F", true)
	fieldVal(t, row, "N", -13.25)
}

// TestNumbersMixedSupportedAndUnsupportedReportsErrUnsupported changes the
// N field type to BCD (0x17) in a copy and requires Read to fail with
// ErrUnsupported. The four supported numeric fields must not be decoded as a
// side effect of the failure.
func TestNumbersMixedSupportedAndUnsupportedReportsErrUnsupported(t *testing.T) {
	data := readFile(t, "testdata/numbers.db")
	// Paradox 7.0 layout: field records start at 0x78 as (fType, fLen) pairs.
	// N is the fifth field, so its fType is at 0x80. Pin the fixture first.
	const nTypeOff = 0x80
	if got, want := data[nTypeOff], byte(0x06); got != want {
		t.Fatalf("numbers.db fixture changed: byte 0x%02X = 0x%02X, want N.fType 0x%02X", nTypeOff, got, want)
	}
	data[nTypeOff] = 0x17 // pxfBCD, still unsupported
	path := writeCopy(t, data)

	tbl, err := gopxlib.Open(path)
	if err != nil {
		t.Fatalf("open patched copy: %v", err)
	}
	defer tbl.Close()

	if _, err := tbl.Read(0); !errors.Is(err, gopxlib.ErrUnsupported) {
		t.Fatalf("read record with BCD field: got %v, want ErrUnsupported", err)
	}
}
