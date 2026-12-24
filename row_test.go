package gopxlib_test

import (
	"errors"
	"math"
	"reflect"
	"testing"

	gopxlib "github.com/GvozdevAD/gopxlib"
)

// getRow reads one record or fails the test.
func getRow(t *testing.T, tbl *gopxlib.Table, index int) gopxlib.Row {
	t.Helper()
	row, err := tbl.Read(index)
	if err != nil {
		t.Fatalf("read record %d: %v", index, err)
	}
	return row
}

// getPair returns ID and NAME with their ok flags for comparison.
func getPair(t *testing.T, row gopxlib.Row) (any, bool, any, bool) {
	t.Helper()
	id, okID := row.Get("ID")
	name, okName := row.Get("NAME")
	if !okID || !okName {
		t.Fatalf("row misses fields: ID ok=%v, NAME ok=%v", okID, okName)
	}
	return id, okID, name, okName
}

// TestReadReturnsFixedRecords proves that Read decodes both fields of each
// record of people.db with the exact value and Go type. Swapping record or
// field indices, or returning the wrong Go type, must fail here.
func TestReadReturnsFixedRecords(t *testing.T) {
	tbl := openFixture(t, "people.db")
	for index, want := range map[int]struct {
		id   int32
		name string
	}{
		0: {13, "Ada"},
		1: {87, "Boris"},
		2: {50, "Clara"},
	} {
		row := getRow(t, tbl, index)

		raw, _ := row.Get("ID")
		id, ok := raw.(int32)
		if !ok {
			t.Fatalf("record %d ID: got %T (%v), want int32", index, raw, raw)
		}
		if id != want.id {
			t.Fatalf("record %d ID: got %d, want %d", index, id, want.id)
		}

		raw, _ = row.Get("NAME")
		name, ok := raw.(string)
		if !ok {
			t.Fatalf("record %d NAME: got %T (%v), want string", index, raw, raw)
		}
		if name != want.name {
			t.Fatalf("record %d NAME: got %q, want %q", index, name, want.name)
		}
	}
}

// TestReadDoesNotReusePreviousRecordBuffer reads record 0, then record 1,
// and checks that the already returned row is unchanged. Reusing one C
// buffer for every read must fail here.
func TestReadDoesNotReusePreviousRecordBuffer(t *testing.T) {
	tbl := openFixture(t, "people.db")
	first := getRow(t, tbl, 0)
	second := getRow(t, tbl, 1)

	id, _, name, _ := getPair(t, first)
	if id, name := id.(int32), name.(string); id != 13 || name != "Ada" {
		t.Fatalf("first row after reading second: got (%d, %q), want (13, Ada)", id, name)
	}
	id, _, name, _ = getPair(t, second)
	if id, name := id.(int32), name.(string); id != 87 || name != "Boris" {
		t.Fatalf("second row: got (%d, %q), want (87, Boris)", id, name)
	}
}

// TestRowSurvivesClose reads a record, closes the table, and still reads
// the row values. Row must be a snapshot that does not hold the Table.
func TestRowSurvivesClose(t *testing.T) {
	tbl, err := gopxlib.Open("testdata/people.db")
	if err != nil {
		t.Fatal(err)
	}
	row := getRow(t, tbl, 0)
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	id, _, name, _ := getPair(t, row)
	if id, name := id.(int32), name.(string); id != 13 || name != "Ada" {
		t.Fatalf("row after Close: got (%d, %q), want (13, Ada)", id, name)
	}
}

// TestReadRejectsOutOfRangeIndices checks the boundary before the Go int is
// converted to a C int: negative, Count, and a value too large for C.int
// must all be rejected with ErrOutOfRange.
func TestReadRejectsOutOfRangeIndices(t *testing.T) {
	tbl := openFixture(t, "people.db")
	for _, index := range []int{-1, 3, math.MaxInt64} {
		if _, err := tbl.Read(index); !errors.Is(err, gopxlib.ErrOutOfRange) {
			t.Fatalf("read record %d: got %v, want ErrOutOfRange", index, err)
		}
	}
}

// TestReadEmptyTableRejectsOnlyIndex proves that a table with zero records
// has no readable index at all.
func TestReadEmptyTableRejectsOnlyIndex(t *testing.T) {
	tbl := openFixture(t, "empty.db")
	if _, err := tbl.Read(0); !errors.Is(err, gopxlib.ErrOutOfRange) {
		t.Fatalf("read record 0 of empty table: got %v, want ErrOutOfRange", err)
	}
}

// TestReadAfterCloseReturnsErrClosed checks the closed-table contract for
// Read.
func TestReadAfterCloseReturnsErrClosed(t *testing.T) {
	tbl, err := gopxlib.Open("testdata/people.db")
	if err != nil {
		t.Fatal(err)
	}
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.Read(0); !errors.Is(err, gopxlib.ErrClosed) {
		t.Fatalf("read after close: got %v, want ErrClosed", err)
	}
}

// TestGetUnknownName distinguishes an unknown field (nil, false) from a
// NULL value (nil, true).
func TestGetUnknownName(t *testing.T) {
	tbl := openFixture(t, "people.db")
	row := getRow(t, tbl, 0)
	v, ok := row.Get("NOPE")
	if ok || v != nil {
		t.Fatalf("Get(NOPE): got (%v, %v), want (nil, false)", v, ok)
	}
}

// TestReadDistinguishesNullZeroAndValue proves that NULL and zero are
// different values for Long, and that a NULL Alpha is (nil, true) while a
// present value is (value, true). Treating 0 as NULL must fail here.
func TestReadDistinguishesNullZeroAndValue(t *testing.T) {
	tbl := openFixture(t, "nulls.db")
	count, err := tbl.Count()
	if err != nil {
		t.Fatal(err)
	}
	if count != 4 {
		t.Fatalf("nulls.db: got %d records, want 4", count)
	}
	// index -> (ID, NAME) as returned by Get: (value, ok).
	want := []struct {
		id   any
		name any
	}{
		{nil, "Ada"},        // NULL long next to a value
		{int32(0), nil},     // zero long is not NULL; NULL alpha
		{nil, nil},          // both NULL
		{int32(-13), "Neg"}, // negative long
	}
	for i, w := range want {
		row := getRow(t, tbl, i)
		id, okID := row.Get("ID")
		name, okName := row.Get("NAME")
		if !okID || !okName {
			t.Fatalf("record %d: fields missing (ID ok=%v, NAME ok=%v)", i, okID, okName)
		}
		if !reflect.DeepEqual(id, w.id) || !reflect.DeepEqual(name, w.name) {
			t.Fatalf("record %d: got (%v, %v), want (%v, %v)", i, id, name, w.id, w.name)
		}
	}
}

// Keep the ErrUnsupported contract independent of which known types are
// implemented. The first field in the temporary copy has an unknown type.
func TestReadUnsupportedTypeReportsErrUnsupported(t *testing.T) {
	data := readFile(t, "testdata/people.db")
	// In this fixture the field records start at 0x78. ID is the first
	// record, fType at 0x78. Pin the fixture before patching.
	const idTypeOff = 0x78
	if len(data) <= idTypeOff+1 || data[idTypeOff+1] != 4 {
		t.Fatal("expected a four-byte ID in people.db")
	}
	if got, want := data[idTypeOff], byte(0x04); got != want {
		t.Fatalf("people.db fixture changed: byte 0x%02X = 0x%02X, want ID.fType 0x%02X", idTypeOff, got, want)
	}
	data[idTypeOff] = 0x30
	path := writeCopy(t, data)

	tbl, err := gopxlib.Open(path)
	if err != nil {
		t.Fatalf("open patched copy: %v", err)
	}
	defer tbl.Close()

	if _, err := tbl.Read(0); !errors.Is(err, gopxlib.ErrUnsupported) {
		t.Fatalf("read record with unknown field: got %v, want ErrUnsupported", err)
	}
}
