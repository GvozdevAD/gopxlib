package gopxlib_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// TestFieldsReportsNamesKindsAndSizes pins the on-disk schema of people.db:
// two fields, ID Long(4) first and NAME Alpha(16) second. A swapped field
// order, a wrong kind, or a wrong size must fail this test.
func TestFieldsReportsNamesKindsAndSizes(t *testing.T) {
	tbl := openFixture(t, "people.db")

	got, err := tbl.Fields()
	if err != nil {
		t.Fatalf("fields people.db: %v", err)
	}
	want := []gopxlib.Field{
		{Name: "ID", Kind: gopxlib.KindLong, RawType: 0x04, Size: 4},
		{Name: "NAME", Kind: gopxlib.KindAlpha, RawType: 0x01, Size: 16},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("people.db fields: got %v, want %v", got, want)
	}
}

// TestEmptyTableFields pins the schema of empty.db: exactly one field,
// ID Long(4), and zero records. A swapped Fields/Records count or a
// hardcoded "two fields" answer must fail this test.
func TestEmptyTableFields(t *testing.T) {
	tbl := openFixture(t, "empty.db")

	got, err := tbl.Fields()
	if err != nil {
		t.Fatalf("fields empty.db: %v", err)
	}
	want := []gopxlib.Field{
		{Name: "ID", Kind: gopxlib.KindLong, RawType: 0x04, Size: 4},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("empty.db fields: got %v, want %v", got, want)
	}
	if n, err := tbl.Count(); err != nil {
		t.Fatalf("count empty.db: %v", err)
	} else if n != 0 {
		t.Fatalf("empty.db: got %d records, want 0", n)
	}
}

// TestFieldsSliceIsIndependent ensures the returned slice is a fresh copy.
// Appending to or mutating it must not change the next Fields() result.
func TestFieldsSliceIsIndependent(t *testing.T) {
	tbl := openFixture(t, "people.db")

	first, err := tbl.Fields()
	if err != nil {
		t.Fatalf("first fields: %v", err)
	}
	first = append(first, gopxlib.Field{Name: "INJECTED"})
	first[0].Name = "MUTATED"

	second, err := tbl.Fields()
	if err != nil {
		t.Fatalf("second fields: %v", err)
	}
	want := []gopxlib.Field{
		{Name: "ID", Kind: gopxlib.KindLong, RawType: 0x04, Size: 4},
		{Name: "NAME", Kind: gopxlib.KindAlpha, RawType: 0x01, Size: 16},
	}
	if !slices.Equal(second, want) {
		t.Fatalf("second fields after mutating the first slice: got %v, want %v", second, want)
	}
}

// TestFieldsAfterClose returns ErrClosed once the table is closed, so a
// caller can distinguish "schema read failed" from "table gone".
func TestFieldsAfterClose(t *testing.T) {
	tbl := openFixture(t, "people.db")

	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	_, err := tbl.Fields()
	if !errors.Is(err, gopxlib.ErrClosed) {
		t.Fatalf("fields after close: got %v, want errors.Is ErrClosed", err)
	}
}

// TestFieldsConcurrentWithClose calls Fields() from several goroutines while
// the main goroutine closes the table. Every call must return either the
// full schema or ErrClosed — nothing else — and no call may deadlock.
func TestFieldsConcurrentWithClose(t *testing.T) {
	tbl := openFixture(t, "people.db")

	type outcome struct {
		err    error
		fields []gopxlib.Field
	}
	res := make(chan outcome, 8)
	for range 8 {
		go func() {
			fields, err := tbl.Fields()
			res <- outcome{err: err, fields: fields}
		}()
	}
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	for range 8 {
		o := <-res
		if o.err != nil {
			if !errors.Is(o.err, gopxlib.ErrClosed) {
				t.Errorf("concurrent fields: unexpected error %v", o.err)
			}
			continue
		}
		want := []gopxlib.Field{
			{Name: "ID", Kind: gopxlib.KindLong, RawType: 0x04, Size: 4},
			{Name: "NAME", Kind: gopxlib.KindAlpha, RawType: 0x01, Size: 16},
		}
		if !slices.Equal(o.fields, want) {
			t.Errorf("concurrent fields: got %v, want %v", o.fields, want)
		}
	}
}

// TestFieldsPreservesUnknownTypeCode patches the NAME field's type code to
// 0x30 (no known Paradox type) and checks that the schema still parses:
// Kind must be KindUnknown, RawType must preserve 0x30, and the remaining
// metadata (name, size) must survive. Losing the raw code or panicking on
// an unknown type must fail here.
func TestFieldsPreservesUnknownTypeCode(t *testing.T) {
	data := readFile(t, "testdata/people.db")

	// people.db is Paradox 7.0. The field-description records start at 0x78;
	// each record is fType (1 byte) + fSize (1 byte):
	//   0x78 ID.fType (0x04 Long)  0x79 ID.fSize (0x04)
	//   0x7A NAME.fType (0x01 Alpha) 0x7B NAME.fSize (0x10)
	const idTypeOff, idSizeOff = 0x78, 0x79
	const nameTypeOff, nameSizeOff = 0x7A, 0x7B

	// Pin the fixture layout before patching. If the test database is ever
	// regenerated with a different structure, fail loudly here instead of
	// silently patching the wrong byte.
	if got, want := data[idTypeOff], byte(0x04); got != want {
		t.Fatalf("people.db fixture changed: byte 0x%02X = 0x%02X, want ID.fType 0x%02X", idTypeOff, got, want)
	}
	if got, want := data[idSizeOff], byte(0x04); got != want {
		t.Fatalf("people.db fixture changed: byte 0x%02X = 0x%02X, want ID.fSize 0x%02X", idSizeOff, got, want)
	}
	if got, want := data[nameTypeOff], byte(0x01); got != want {
		t.Fatalf("people.db fixture changed: byte 0x%02X = 0x%02X, want NAME.fType 0x%02X", nameTypeOff, got, want)
	}
	if got, want := data[nameSizeOff], byte(0x10); got != want {
		t.Fatalf("people.db fixture changed: byte 0x%02X = 0x%02X, want NAME.fSize 0x%02X", nameSizeOff, got, want)
	}

	// Change only NAME.fType to an unknown Paradox code; ID must stay intact.
	data[nameTypeOff] = 0x30
	path := writeCopy(t, data)

	tbl, err := gopxlib.Open(path)
	if err != nil {
		t.Fatalf("open patched copy: %v", err)
	}
	defer tbl.Close()

	got, err := tbl.Fields()
	if err != nil {
		t.Fatalf("fields patched: %v", err)
	}
	want := []gopxlib.Field{
		{Name: "ID", Kind: gopxlib.KindLong, RawType: 0x04, Size: 4},
		{Name: "NAME", Kind: gopxlib.KindUnknown, RawType: 0x30, Size: 16},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("patched fields: got %v, want %v", got, want)
	}
}

// TestKindFromCode maps raw Paradox type codes to Kind. Unknown codes must
// become KindUnknown without panicking. A missing case in the switch, a
// typo in a constant, or a panic on 0xFF must all fail here.
func TestKindFromCode(t *testing.T) {
	cases := []struct {
		code byte
		want gopxlib.Kind
	}{
		{0x01, gopxlib.KindAlpha},
		{0x02, gopxlib.KindDate},
		{0x03, gopxlib.KindShort},
		{0x04, gopxlib.KindLong},
		{0x05, gopxlib.KindCurrency},
		{0x06, gopxlib.KindNumber},
		{0x09, gopxlib.KindLogical},
		{0x0C, gopxlib.KindMemoBLOB},
		{0x0D, gopxlib.KindBLOB},
		{0x0E, gopxlib.KindFmtMemoBLOB},
		{0x0F, gopxlib.KindOLE},
		{0x10, gopxlib.KindGraphic},
		{0x14, gopxlib.KindTime},
		{0x15, gopxlib.KindTimestamp},
		{0x16, gopxlib.KindAutoInc},
		{0x17, gopxlib.KindBCD},
		{0x18, gopxlib.KindBytes},
		{0x00, gopxlib.KindUnknown},
		{0x07, gopxlib.KindUnknown},
		{0x08, gopxlib.KindUnknown},
		{0x11, gopxlib.KindUnknown},
		{0x12, gopxlib.KindUnknown},
		{0x13, gopxlib.KindUnknown},
		{0x19, gopxlib.KindUnknown},
		{0xFF, gopxlib.KindUnknown},
	}
	for _, tc := range cases {
		if got := gopxlib.KindFromCode(tc.code); got != tc.want {
			t.Errorf("KindFromCode(0x%02x): got %v, want %v", tc.code, got, tc.want)
		}
	}
}

func TestNegativeKindHasDiagnosticName(t *testing.T) {
	if got := gopxlib.Kind(-1).String(); got != "Kind(unknown)" {
		t.Fatalf("Kind(-1).String(): got %q, want Kind(unknown)", got)
	}
}
