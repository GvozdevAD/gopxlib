package gopxlib_test

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/GvozdevAD/gopxlib"
)

// Update replaces one record in place: the target field changes, every
// other field and record stays exactly as stored, and the record count is
// unchanged.
func TestUpdateReplacesOnlyTargetRecord(t *testing.T) {
	tbl, _ := openWriteCopy(t, "people.db")
	if err := tbl.Update(1, map[string]any{"NAME": "Nina"}); err != nil {
		t.Fatalf("update record 1: %v", err)
	}
	got := getRow(t, tbl, 1)
	fieldVal(t, got, "ID", int32(87))
	fieldVal(t, got, "NAME", "Nina")
	got = getRow(t, tbl, 0)
	fieldVal(t, got, "ID", int32(13))
	fieldVal(t, got, "NAME", "Ada")
	got = getRow(t, tbl, 2)
	fieldVal(t, got, "ID", int32(50))
	fieldVal(t, got, "NAME", "Clara")
	if count, err := tbl.Count(); err != nil || count != 3 {
		t.Fatalf("count: got %d, %v; want 3 (update does not add records)", count, err)
	}
}

// The file must equal the original except for the updated field's stored
// bytes: "Nina" plus NUL padding to the 16-byte width, all other records
// and fields byte-for-byte.
func TestUpdateKeepsUntouchedFieldBytes(t *testing.T) {
	src := readFile(t, "testdata/people.db")
	// Anchor on the fixture layout: record 1 is ID=87 followed by NAME
	// "Boris". Fail loudly if the fixture is ever regenerated differently.
	i := bytes.Index(src, []byte{0x80, 0x00, 0x00, 0x57})
	if i < 0 || !bytes.Equal(src[i+4:i+9], []byte("Boris")) {
		t.Fatal("people.db fixture changed: record 1 is no longer ID=87, NAME=Boris")
	}
	nameOff := i + 4
	want := append([]byte(nil), src...)
	copy(want[nameOff:nameOff+16], append([]byte("Nina"), make([]byte, 12)...))

	tbl, p := openWriteCopy(t, "people.db")
	if err := tbl.Update(1, map[string]any{"NAME": "Nina"}); err != nil {
		t.Fatalf("update record 1: %v", err)
	}
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	assertUnchanged(t, p, want)

	// Reopened read-only: the same values survive.
	ro, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer ro.Close()
	got := getRow(t, ro, 1)
	fieldVal(t, got, "ID", int32(87))
	fieldVal(t, got, "NAME", "Nina")
}

// A field that is not part of the change set keeps its stored value.
func TestUpdateKeepsFieldsWithoutAKey(t *testing.T) {
	tbl, _ := openWriteCopy(t, "people.db")
	if err := tbl.Update(0, map[string]any{"NAME": "Bob"}); err != nil {
		t.Fatalf("update record 0: %v", err)
	}
	got := getRow(t, tbl, 0)
	fieldVal(t, got, "ID", int32(13)) // absent from the change set
	fieldVal(t, got, "NAME", "Bob")
	got = getRow(t, tbl, 1)
	fieldVal(t, got, "ID", int32(87))
	fieldVal(t, got, "NAME", "Boris") // other record untouched
	got = getRow(t, tbl, 2)
	fieldVal(t, got, "ID", int32(50))
	fieldVal(t, got, "NAME", "Clara")
}

// nil in a change set sets the field to NULL where the format allows it;
// AutoInc and Bytes reject nil, and a table with a BCD field rejects every
// update (see TestUpdateRejectsBCDTable).
func TestUpdateNullValues(t *testing.T) {
	tbl, _ := openWriteCopy(t, "nulls.db")
	// Record 0: ID NULL, NAME "Ada" -> NAME becomes NULL, ID stays NULL.
	if err := tbl.Update(0, map[string]any{"NAME": nil}); err != nil {
		t.Fatalf("update record 0: %v", err)
	}
	got := getRow(t, tbl, 0)
	if v, _ := got.Get("ID"); v != nil {
		t.Fatalf("record 0 ID: got %v, want nil (untouched NULL stays NULL)", v)
	}
	if v, _ := got.Get("NAME"); v != nil {
		t.Fatalf("record 0 NAME: got %v, want nil", v)
	}
	// The other records are untouched.
	got = getRow(t, tbl, 1)
	fieldVal(t, got, "ID", int32(0))
	if v, _ := got.Get("NAME"); v != nil {
		t.Fatalf("record 1 NAME: got %v, want nil (untouched NULL)", v)
	}
	got = getRow(t, tbl, 3)
	fieldVal(t, got, "ID", int32(-13))
	fieldVal(t, got, "NAME", "Neg")
	// Record 1: a real value and a NULL next to each other.
	if err := tbl.Update(1, map[string]any{"ID": nil}); err != nil {
		t.Fatalf("update record 1: %v", err)
	}
	got = getRow(t, tbl, 1)
	if v, _ := got.Get("ID"); v != nil {
		t.Fatalf("record 1 ID: got %v, want nil (zero Long becomes NULL)", v)
	}

	// nil for an AutoInc field: pxlib would store a generated counter
	// value, so the requested NULL cannot be preserved.
	num, np := openWriteCopy(t, "numbers.db")
	numOriginal := readFile(t, "testdata/numbers.db")
	expectErr(t, "nil for AutoInc", num.Update(2, map[string]any{"A": nil}), gopxlib.ErrInvalidValue)
	assertUnchanged(t, np, numOriginal)
}

// pxlib 0.6.10 corrupts the BCD scale on write (px_convert_data passes the
// field width where PX_put_data_bcd expects the number of decimal digits),
// so a table with a BCD field rejects every update, even one that does not
// touch the BCD field.
func TestUpdateRejectsBCDTable(t *testing.T) {
	tbl, p := openWriteCopy(t, "amounts.db")
	original := readFile(t, "testdata/amounts.db")

	expectErr(t, "valid Currency change", tbl.Update(0, map[string]any{"PRICE": 0.5}), gopxlib.ErrUnsupported)
	expectErr(t, "Long change", tbl.Update(0, map[string]any{"ID": int32(99)}), gopxlib.ErrUnsupported)
	expectErr(t, "Bytes change", tbl.Update(0, map[string]any{"DATA": []byte{1, 2, 3, 4, 5}}), gopxlib.ErrUnsupported)
	expectErr(t, "BCD change", tbl.Update(0, map[string]any{"EXACT": "1.2345"}), gopxlib.ErrUnsupported)
	err := tbl.Update(0, map[string]any{"PRICE": 0.5})
	if err == nil {
		t.Fatal("expected an error for a BCD table")
	}

	assertUnchanged(t, p, original)
}

// Bytes round-trip byte for byte, including 0x00 and 0xFF bytes; a
// wrong-width or nil payload is rejected.
func TestUpdateBytesFieldExactBytes(t *testing.T) {
	tbl, p := bytesFieldTable(t)

	readN := func(i int) []byte {
		t.Helper()
		v, ok := getRow(t, tbl, i).Get("N")
		if !ok {
			t.Fatalf("record %d N is not part of the row", i)
		}
		b, ok := v.([]byte)
		if !ok {
			t.Fatalf("record %d N: got %T, want []byte", i, v)
		}
		return b
	}
	wants := make([][]byte, 5)
	for i := range wants {
		wants[i] = readN(i)
	}

	payload := []byte{0x00, 0xFF, 0x00, 0x10, 0x00, 0x2A, 0x81, 0x02}
	if err := tbl.Update(2, map[string]any{"N": payload}); err != nil {
		t.Fatalf("update bytes: %v", err)
	}
	if got := readN(2); !reflect.DeepEqual(got, payload) {
		t.Fatalf("record 2 N: got %v, want %v", got, payload)
	}
	// The other records are untouched, and the other fields of record 2.
	for i, want := range wants {
		if i == 2 {
			continue
		}
		if got := readN(i); !reflect.DeepEqual(got, want) {
			t.Fatalf("record %d N changed: got %v, want %v", i, got, want)
		}
	}
	got := getRow(t, tbl, 2)
	fieldVal(t, got, "S", int16(-13))
	fieldVal(t, got, "L", int32(-42))
	fieldVal(t, got, "A", int32(42))
	fieldVal(t, got, "F", true)

	// An all-zero slice is a valid Bytes value, not a NULL.
	zeros := make([]byte, 8)
	if err := tbl.Update(4, map[string]any{"N": zeros}); err != nil {
		t.Fatalf("update all-zero bytes: %v", err)
	}
	if got := readN(4); !reflect.DeepEqual(got, zeros) {
		t.Fatalf("record 4 N: got %v, want an 8-byte zero slice", got)
	}

	current, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	expectErr(t, "3 bytes for 8", tbl.Update(2, map[string]any{"N": []byte{1, 2, 3}}), gopxlib.ErrInvalidValue)
	expectErr(t, "9 bytes for 8", tbl.Update(2, map[string]any{"N": make([]byte, 9)}), gopxlib.ErrInvalidValue)
	// nil for Bytes: pxlib would leave the field zero, which reads back as
	// a valid byte slice, so the requested NULL cannot be preserved.
	expectErr(t, "nil for Bytes", tbl.Update(2, map[string]any{"N": nil}), gopxlib.ErrInvalidValue)
	assertUnchanged(t, p, current)
}

// Numeric updates: only the target field changes, and zero is distinct
// from NULL in the stored bytes (the Paradox zero encoding, not all zeros).
func TestUpdateNumericValuesAndZeroEncoding(t *testing.T) {
	tbl, p := openWriteCopy(t, "numbers.db")

	// Record 0 stores S=0, L=0, F=false, N=0.0 next to A=17: every
	// untouched field is a zero or NULL round-trip case.
	if err := tbl.Update(0, map[string]any{"S": int16(17)}); err != nil {
		t.Fatalf("update record 0: %v", err)
	}
	checkNumericRow(t, getRow(t, tbl, 0), wantRec{int16(17), int32(0), int32(17), false, 0.0})

	// Record 2 has a valued AutoInc field: set S and L to zero (present,
	// not NULL) and back to NULL again; A, F and N keep their values.
	if err := tbl.Update(2, map[string]any{"S": int16(0), "L": int32(0)}); err != nil {
		t.Fatalf("update record 2: %v", err)
	}
	checkNumericRow(t, getRow(t, tbl, 2), wantRec{int16(0), int32(0), int32(42), true, -13.25})
	if err := tbl.Update(2, map[string]any{"S": nil, "L": nil}); err != nil {
		t.Fatalf("update record 2 back to NULL: %v", err)
	}
	checkNumericRow(t, getRow(t, tbl, 2), wantRec{nil, nil, int32(42), true, -13.25})

	// Record 1 has a NULL AutoInc field: pxlib would replace the NULL with
	// a generated counter value and advance the header counter, so the
	// update is rejected before the file is touched.
	current, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	expectErr(t, "NULL AutoInc in record", tbl.Update(1, map[string]any{"S": int16(0)}), gopxlib.ErrUnsupported)
	assertUnchanged(t, p, current)

	// Zero is stored as 0x80 00 (Short), not as the all-zero NULL encoding.
	if err := tbl.Update(2, map[string]any{"S": int16(0)}); err != nil {
		t.Fatalf("update record 2: %v", err)
	}
	now, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// Record 2 now stores S=0, L=NULL and A=42 next to each other; the
	// anchor pins all three byte-for-byte: the zero encoding (80 00) is
	// distinct from the NULL encoding (00 00 00 00) of the field next to
	// it.
	k := bytes.Index(now, []byte{0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x80, 0x00, 0x00, 0x2A})
	if k < 0 {
		t.Fatal("record 2 no longer stores S=0 (80 00), L=NULL (00 00 00 00), A=42")
	}

	current, err = os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	expectErr(t, "MinInt16 for Short", tbl.Update(2, map[string]any{"S": math.MinInt16}), gopxlib.ErrInvalidValue)
	expectErr(t, "MinInt32 for Long", tbl.Update(2, map[string]any{"L": math.MinInt32}), gopxlib.ErrInvalidValue)
	assertUnchanged(t, p, current)
}

// Temporal updates: only the target field changes; NULL is allowed for all
// three; wrong location or precision is rejected.
func TestUpdateTemporalValues(t *testing.T) {
	tbl, p := openWriteCopy(t, "temporal.db")

	local := func() time.Time {
		t.Helper()
		loc, err := time.LoadLocation("America/New_York")
		if err != nil {
			t.Skip("no tzdata for America/New_York")
		}
		return time.Date(2000, 2, 29, 12, 0, 0, 0, loc)
	}

	// Record 0: only CLOCK changes.
	if err := tbl.Update(0, map[string]any{"CLOCK": 6*time.Hour + 30*time.Second}); err != nil {
		t.Fatalf("update record 0: %v", err)
	}
	got := getRow(t, tbl, 0)
	fieldVal(t, got, "CLOCK", 6*time.Hour+30*time.Second)
	fieldVal(t, got, "DAY", temporalUTC(2000, 2, 29, 0, 0, 0, 0))
	fieldVal(t, got, "STAMP", temporalUTC(2000, 2, 29, 23, 59, 59, 999))
	fieldVal(t, got, "ID", int32(42))

	// Record 3: only DAY changes.
	if err := tbl.Update(3, map[string]any{"DAY": temporalUTC(1900, 3, 2, 0, 0, 0, 0)}); err != nil {
		t.Fatalf("update record 3: %v", err)
	}
	got = getRow(t, tbl, 3)
	fieldVal(t, got, "DAY", temporalUTC(1900, 3, 2, 0, 0, 0, 0))
	fieldVal(t, got, "CLOCK", 12*time.Hour+34*time.Minute+56*time.Second+789*time.Millisecond)
	fieldVal(t, got, "STAMP", temporalUTC(1970, 1, 1, 0, 0, 0, 1))
	fieldVal(t, got, "ID", int32(22))

	// Record 2: all temporals become NULL; ID stays -12.
	if err := tbl.Update(2, map[string]any{"DAY": nil, "CLOCK": nil, "STAMP": nil}); err != nil {
		t.Fatalf("update record 2: %v", err)
	}
	got = getRow(t, tbl, 2)
	for _, name := range []string{"DAY", "CLOCK", "STAMP"} {
		if v, _ := got.Get(name); v != nil {
			t.Fatalf("record 2 %s: got %v, want nil", name, v)
		}
	}
	fieldVal(t, got, "ID", int32(-12))

	current, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	expectErr(t, "day not midnight", tbl.Update(4, map[string]any{"DAY": temporalUTC(1900, 3, 1, 12, 0, 0, 0)}), gopxlib.ErrInvalidValue)
	expectErr(t, "day local time", tbl.Update(4, map[string]any{"DAY": local()}), gopxlib.ErrInvalidValue)
	expectErr(t, "clock negative", tbl.Update(0, map[string]any{"CLOCK": -time.Millisecond}), gopxlib.ErrInvalidValue)
	expectErr(t, "clock past midnight", tbl.Update(0, map[string]any{"CLOCK": 86_400_000 * time.Millisecond}), gopxlib.ErrInvalidValue)
	expectErr(t, "clock sub-millisecond", tbl.Update(0, map[string]any{"CLOCK": 1500 * time.Microsecond}), gopxlib.ErrInvalidValue)
	expectErr(t, "stamp local time", tbl.Update(0, map[string]any{"STAMP": local()}), gopxlib.ErrInvalidValue)
	expectErr(t, "stamp sub-millisecond", tbl.Update(0, map[string]any{"STAMP": temporalUTC(2000, 2, 29, 0, 0, 0, 0).Add(time.Microsecond)}), gopxlib.ErrInvalidValue)
	assertUnchanged(t, p, current)
}

// An update in the second data block works the same way: pxlib locates
// the record's own block, and the first block's records are untouched.
func TestUpdateInSecondBlock(t *testing.T) {
	tbl, _ := openWriteCopy(t, "people.db")
	count, err := tbl.Count()
	if err != nil || count != 3 {
		t.Fatalf("count: got %d, %v; want 3", count, err)
	}
	var n int
	for i := 0; count <= 102; i++ {
		n, err = tbl.Insert(int32(1000+i), "Fill")
		if err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
		count++
	}
	// 102 records per block, so n is the first record of the second block.
	if n < 102 {
		t.Fatalf("insert position: got %d, want at least 102 (second block)", n)
	}
	if err := tbl.Update(n, map[string]any{"NAME": "Last"}); err != nil {
		t.Fatalf("update record %d: %v", n, err)
	}
	got := getRow(t, tbl, n)
	fieldVal(t, got, "ID", int32(1099))
	fieldVal(t, got, "NAME", "Last")
	// A record of the first block is untouched.
	got = getRow(t, tbl, 0)
	fieldVal(t, got, "ID", int32(13))
	fieldVal(t, got, "NAME", "Ada")
	got = getRow(t, tbl, 101)
	fieldVal(t, got, "ID", int32(1098))
	fieldVal(t, got, "NAME", "Fill")
	if c, err := tbl.Count(); err != nil || c != 103 {
		t.Fatalf("count after: got %d, %v; want 103", c, err)
	}
}

// A modification through the same table (or a copy of it) must end a
// running iteration with exactly one explicit error, like Insert does.
func TestUpdateDuringRowsEndsIteration(t *testing.T) {
	tbl, _ := openWriteCopy(t, "people.db")
	cp := *tbl
	var rows int
	var lastErr error
	for _, err := range tbl.Rows() {
		if err != nil {
			lastErr = err
			break
		}
		rows++
		if rows == 1 {
			if err := cp.Update(0, map[string]any{"NAME": "Zed"}); err != nil {
				t.Fatalf("update during iteration: %v", err)
			}
		}
	}
	if !errors.Is(lastErr, gopxlib.ErrTableModified) {
		t.Fatalf("iteration error: got %v, want %v", lastErr, gopxlib.ErrTableModified)
	}
	if rows != 1 {
		t.Fatalf("rows before the error: got %d, want 1", rows)
	}
	// The table itself is still usable afterwards.
	if count, err := tbl.Count(); err != nil || count != 3 {
		t.Fatalf("count after: got %d, %v; want 3", count, err)
	}
	got := getRow(t, tbl, 0)
	fieldVal(t, got, "NAME", "Zed")
}

// A Row snapshot stays readable and unchanged after the table is updated.
func TestUpdateKeepsRowSnapshots(t *testing.T) {
	tbl, _ := openWriteCopy(t, "people.db")
	before := getRow(t, tbl, 0)
	fieldVal(t, before, "NAME", "Ada")
	if err := tbl.Update(0, map[string]any{"NAME": "Nina"}); err != nil {
		t.Fatalf("update record 0: %v", err)
	}
	if v, _ := before.Get("NAME"); v != "Ada" {
		t.Fatalf("snapshot NAME: got %v, want Ada (the snapshot must not change)", v)
	}
	got := getRow(t, tbl, 0)
	fieldVal(t, got, "NAME", "Nina")
}

// The update is flushed to the file before it returns: an independent
// reader sees the new value before the writer is closed, and the value
// survives a reopen.
func TestUpdateVisibleToIndependentReader(t *testing.T) {
	tbl, p := openWriteCopy(t, "people.db")
	if err := tbl.Update(1, map[string]any{"NAME": "Nina"}); err != nil {
		t.Fatalf("update record 1: %v", err)
	}
	ro, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("independent reader open: %v", err)
	}
	defer ro.Close()
	if count, err := ro.Count(); err != nil || count != 3 {
		t.Fatalf("independent reader count: got %d, %v; want 3", count, err)
	}
	got := getRow(t, ro, 1)
	fieldVal(t, got, "NAME", "Nina")

	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	ro2, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer ro2.Close()
	if count, err := ro2.Count(); err != nil || count != 3 {
		t.Fatalf("reopened count: got %d, %v; want 3", count, err)
	}
	got = getRow(t, ro2, 1)
	fieldVal(t, got, "ID", int32(87))
	fieldVal(t, got, "NAME", "Nina")
	got = getRow(t, ro2, 0)
	fieldVal(t, got, "NAME", "Ada")
}

// An Alpha field with a NUL embedded by a foreign writer (BUG 2.1) cannot
// be written back byte-exactly: pxlib truncates it at the first NUL on the
// way to the file, so updating that record is rejected instead of
// silently losing the bytes after the NUL.
func TestUpdateRejectsEmbeddedNULInUntouchedAlpha(t *testing.T) {
	src := readFile(t, "testdata/people.db")
	// Anchor on record 1: ID=87 followed by NAME "Boris".
	i := bytes.Index(src, []byte{0x80, 0x00, 0x00, 0x57})
	if i < 0 || !bytes.Equal(src[i+4:i+9], []byte("Boris")) {
		t.Fatal("people.db fixture changed: record 1 is no longer ID=87, NAME=Boris")
	}
	patched := append([]byte(nil), src...)
	patched[i+5] = 0 // "Boris" -> "B\0ris": a NUL with data after it
	// A writable copy: the update gate, not the OS, must reject the call.
	p := filepath.Join(t.TempDir(), "nul.DB")
	if err := os.WriteFile(p, patched, 0o600); err != nil {
		t.Fatal(err)
	}
	before := readFile(t, p)

	tbl, err := gopxlib.Open(p, gopxlib.WithWrite())
	if err != nil {
		t.Fatalf("open patched copy with WithWrite: %v", err)
	}
	defer tbl.Close()

	err = tbl.Update(1, map[string]any{"ID": int32(88)})
	if !errors.Is(err, gopxlib.ErrAlphaNUL) {
		t.Fatalf("update record 1: got %v, want an error wrapping %v", err, gopxlib.ErrAlphaNUL)
	}
	assertUnchanged(t, p, before)
}
