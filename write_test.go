package gopxlib_test

import (
	"bytes"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GvozdevAD/gopxlib"
)

// S12/S13 stage boundary: Update and Delete are fully validated but not
// implemented yet, so a valid request is ErrUnsupported and the file must
// stay byte-identical. For Insert the only remaining ErrUnsupported is a
// BCD field (pxlib 0.6.10 corrupts its scale on write).
var s10Boundary = gopxlib.ErrUnsupported

// openWriteCopy copies a testdata file (writable, 0600) and opens it with
// WithWrite. It returns the table and the copy's path.
func openWriteCopy(t *testing.T, name string, opts ...gopxlib.Option) (*gopxlib.Table, string) {
	t.Helper()
	data := readFile(t, filepath.Join("testdata", name))
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	tbl, err := gopxlib.Open(p, append([]gopxlib.Option{gopxlib.WithWrite()}, opts...)...)
	if err != nil {
		t.Fatalf("open %s with WithWrite: %v", name, err)
	}
	t.Cleanup(func() {
		if err := tbl.Close(); err != nil {
			t.Errorf("close %s: %v", name, err)
		}
	})
	return tbl, p
}

func assertUnchanged(t *testing.T, p string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s changed after a rejected operation", p)
	}
}

func expectErr(t *testing.T, label string, err error, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s: got %v, want an error wrapping %v", label, err, want)
	}
}

func TestWithWriteKeepsTableReadable(t *testing.T) {
	tbl, p := openWriteCopy(t, "people.db")
	if count, err := tbl.Count(); err != nil || count != 3 {
		t.Fatalf("count: got %d, %v; want 3", count, err)
	}
	row, err := tbl.Read(0)
	if err != nil {
		t.Fatalf("read record 0: %v", err)
	}
	id, ok := row.Get("ID")
	name, ok2 := row.Get("NAME")
	if !ok || !ok2 || id != int32(13) || name != "Ada" {
		t.Fatalf("record 0: got (%v, %v), want (13, Ada)", id, name)
	}
	assertUnchanged(t, p, readFile(t, "testdata/people.db"))

	// The same file stays readable after the write-mode table is closed.
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	tbl2, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("reopen read-only: %v", err)
	}
	defer tbl2.Close()
	if count, err := tbl2.Count(); err != nil || count != 3 {
		t.Fatalf("reopened count: got %d, %v; want 3", count, err)
	}
}

// people.db has file type 2 (pxfFileTypNonIndexDB). Type 3
// (pxfFileTypNonIncSecIndex) parses the same layout but is an index, so
// pxlib still opens it read-only while the write gate must reject it.
func TestWithWriteRejectsIndexFile(t *testing.T) {
	data := readFile(t, "testdata/people.db")
	if len(data) < 5 || data[4] != 2 {
		t.Fatalf("people.db fixture changed: file type byte = %d, want 2", data[4])
	}
	data[4] = 3
	// A writable copy: the gate, not the OS, must reject the index.
	dir := t.TempDir()
	p := filepath.Join(dir, "index.DB")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}

	tbl, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("open read-only: %v", err)
	}
	if count, err := tbl.Count(); err != nil || count != 3 {
		t.Fatalf("read-only count: got %d, %v; want 3", count, err)
	}
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	_, err = gopxlib.Open(p, gopxlib.WithWrite())
	expectErr(t, "open index with WithWrite", err, gopxlib.ErrUnsupported)
}

func TestWithWriteRejectsBlobFields(t *testing.T) {
	db := readFile(t, "testdata/attachments.db")
	mb := readFile(t, "testdata/attachments.mb")
	dir := t.TempDir()
	dbPath, mbPath := filepath.Join(dir, "attachments.db"), filepath.Join(dir, "attachments.mb")
	if err := os.WriteFile(dbPath, db, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mbPath, mb, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := gopxlib.Open(dbPath, gopxlib.WithWrite())
	expectErr(t, "open BLOB table with WithWrite", err, gopxlib.ErrUnsupported)
	assertUnchanged(t, dbPath, db)
	assertUnchanged(t, mbPath, mb)

	// Read-only access to the same file is unaffected by the gate.
	tbl, err := gopxlib.Open(dbPath)
	if err != nil {
		t.Fatalf("open read-only: %v", err)
	}
	defer tbl.Close()
	if count, err := tbl.Count(); err != nil || count != 7 {
		t.Fatalf("count: got %d, %v; want 7", count, err)
	}
}

func TestInsertValidatesValues(t *testing.T) {
	tbl, p := openWriteCopy(t, "people.db")
	original := readFile(t, "testdata/people.db")

	t.Run("valid_record", func(t *testing.T) {
		n, err := tbl.Insert(int32(13), "Ada")
		if err != nil {
			t.Fatalf("valid insert: %v", err)
		}
		if n != 3 {
			t.Fatalf("record number: got %d, want 3 (previous count)", n)
		}
		row, err := tbl.Read(n)
		if err != nil {
			t.Fatalf("read inserted record: %v", err)
		}
		id, _ := row.Get("ID")
		name, _ := row.Get("NAME")
		if id != int32(13) || name != "Ada" {
			t.Fatalf("record %d: got (%v, %v), want (13, Ada)", n, id, name)
		}
	})
	t.Run("nulls", func(t *testing.T) {
		n, err := tbl.Insert(nil, nil)
		if err != nil {
			t.Fatalf("all-NULL insert: %v", err)
		}
		row, err := tbl.Read(n)
		if err != nil {
			t.Fatalf("read NULL record: %v", err)
		}
		id, ok := row.Get("ID")
		name, ok2 := row.Get("NAME")
		if !ok || id != nil || !ok2 || name != nil {
			t.Fatalf("NULL record: got (%v,%v) (%v,%v), want (nil,true) and (nil,true)", id, ok, name, ok2)
		}
	})
	t.Run("too_few_values", func(t *testing.T) {
		_, err := tbl.Insert(int32(13))
		expectErr(t, "one value for two fields", err, gopxlib.ErrInvalidValue)
	})
	t.Run("too_many_values", func(t *testing.T) {
		_, err := tbl.Insert(int32(13), "Ada", 0)
		expectErr(t, "three values for two fields", err, gopxlib.ErrInvalidValue)
	})
	t.Run("swapped_types", func(t *testing.T) {
		_, err := tbl.Insert("Ada", int32(13))
		expectErr(t, "string for Long field", err, gopxlib.ErrInvalidValue)
		if !strings.Contains(err.Error(), "ID") {
			t.Fatalf("error names the wrong field: %v", err)
		}
	})
	t.Run("wrong_integer_type", func(t *testing.T) {
		_, err := tbl.Insert(int64(13), "Ada")
		expectErr(t, "int64 for Long field", err, gopxlib.ErrInvalidValue)
	})
	t.Run("string_too_long", func(t *testing.T) {
		_, err := tbl.Insert(int32(1), "ABCDEFGHIJKLMNOPQ") // 17 > 16
		expectErr(t, "17-char string in 16-char field", err, gopxlib.ErrInvalidValue)
	})
	t.Run("string_exactly_fits", func(t *testing.T) {
		n, err := tbl.Insert(int32(1), "ABCDEFGHIJKLMNOP") // 16
		if err != nil {
			t.Fatalf("16-char string in 16-char field: %v", err)
		}
		row, err := tbl.Read(n)
		if err != nil {
			t.Fatalf("read exact-fit record: %v", err)
		}
		name, _ := row.Get("NAME")
		if name != "ABCDEFGHIJKLMNOP" {
			t.Fatalf("record %d: got %q, want the 16-char string", n, name)
		}
	})

	// The two successful inserts changed the file; the rejected requests
	// must not. Verify the file is still valid after all of them.
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	tbl2, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer tbl2.Close()
	if count, err := tbl2.Count(); err != nil || count != 6 {
		t.Fatalf("reopened count: got %d, %v; want 6 (3 + 3 inserts)", count, err)
	}

	// A rune the selected code page cannot map must be rejected, not
	// replaced.
	tbl3, p2 := openWriteCopy(t, "people.db", gopxlib.WithEncoding("cp866"))
	_, err = tbl3.Insert(int32(1), "€")
	expectErr(t, "unmapped rune", err, gopxlib.ErrUndecodable)
	assertUnchanged(t, p2, original)
}

func TestInsertValidatesNumbers(t *testing.T) {
	tbl, p := openWriteCopy(t, "numbers.db")

	row := func(s any, l, a any, f any, n any) error {
		_, err := tbl.Insert(s, l, a, f, n)
		return err
	}

	if n, err := func() (int, error) {
		n, err := tbl.Insert(int16(-1), int32(2), int32(3), true, 0.5)
		return n, err
	}(); err != nil {
		t.Fatalf("valid row: %v", err)
	} else if n != 5 {
		t.Fatalf("valid row record number: got %d, want 5 (previous count)", n)
	} else if got, err := tbl.Read(n); err != nil {
		t.Fatalf("read valid row: %v", err)
	} else {
		s, _ := got.Get("S")
		l, _ := got.Get("L")
		a, _ := got.Get("A")
		f, _ := got.Get("F")
		num, _ := got.Get("N")
		if s != int16(-1) || l != int32(2) || a != int32(3) || f != true || num != 0.5 {
			t.Fatalf("record %d: got (%v, %v, %v, %v, %v), want (-1, 2, 3, true, 0.5)", n, s, l, a, f, num)
		}
	}
	// A nil AutoInc would make pxlib generate a counter value; the
	// requested NULL cannot be preserved.
	expectErr(t, "nil AutoInc", row(int16(1), int32(2), nil, true, 0.5), gopxlib.ErrInvalidValue)
	expectErr(t, "int32 for Short", row(int32(1), int32(2), int32(3), true, 0.5), gopxlib.ErrInvalidValue)
	expectErr(t, "int16 for Long", row(int16(1), int16(2), int32(3), true, 0.5), gopxlib.ErrInvalidValue)
	expectErr(t, "float64 for AutoInc", row(int16(1), int32(2), float64(3), true, 0.5), gopxlib.ErrInvalidValue)
	expectErr(t, "int32 for Logical", row(int16(1), int32(2), int32(3), int32(1), 0.5), gopxlib.ErrInvalidValue)
	expectErr(t, "int32 for Number", row(int16(1), int32(2), int32(3), true, 3), gopxlib.ErrInvalidValue)
	expectErr(t, "NaN", row(int16(1), int32(2), int32(3), true, math.NaN()), gopxlib.ErrInvalidValue)
	expectErr(t, "+Inf", row(int16(1), int32(2), int32(3), true, math.Inf(1)), gopxlib.ErrInvalidValue)
	expectErr(t, "-Inf", row(int16(1), int32(2), int32(3), true, math.Inf(-1)), gopxlib.ErrInvalidValue)

	// The one successful insert changed the file; verify it persists.
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	ro, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer ro.Close()
	if count, err := ro.Count(); err != nil || count != 6 {
		t.Fatalf("reopened count: got %d, %v; want 6 (5 + 1 insert)", count, err)
	}
}

func TestInsertValidatesAmounts(t *testing.T) {
	// amounts.db has two BCD fields, and pxlib 0.6.10 corrupts the BCD
	// scale on write, so every row is rejected before the file is touched.
	tbl, p := openWriteCopy(t, "amounts.db")
	original := readFile(t, "testdata/amounts.db")

	row := func(price any, data, exact, whole, tail any) error {
		_, err := tbl.Insert(int32(1), price, data, exact, whole, tail)
		return err
	}

	// ID Long(4), PRICE Currency(8), DATA Bytes(5), EXACT BCD scale 4,
	// WHOLE BCD scale 0, TAIL Bytes(2).
	expectErr(t, "valid row", row(0.25, []byte{1, 2, 3, 4, 5}, "12.3456", "0", []byte{0, 7}), s10Boundary)
	expectErr(t, "nil BCD", row(nil, []byte{0, 0, 0, 0, 0}, nil, nil, []byte{0, 0}), s10Boundary)
	expectErr(t, "BCD scale mismatch", row(0.25, []byte{1, 2, 3, 4, 5}, "12.345", "0", []byte{0, 7}), gopxlib.ErrInvalidValue)
	expectErr(t, "Currency NaN", row(math.NaN(), []byte{1, 2, 3, 4, 5}, "12.3456", "0", []byte{0, 7}), gopxlib.ErrInvalidValue)

	assertUnchanged(t, p, original)
}

func TestInsertValidatesTemporal(t *testing.T) {
	tbl, p := openWriteCopy(t, "temporal.db")

	row := func(day, clock, stamp any) error {
		_, err := tbl.Insert(day, clock, stamp, int32(7))
		return err
	}

	day := func(y, m int, d, h int) time.Time { return time.Date(y, time.Month(m), d, h, 0, 0, 0, time.UTC) }

	wantDay := func(n int, d time.Time, clock time.Duration, stamp time.Time) {
		t.Helper()
		got, err := tbl.Read(n)
		if err != nil {
			t.Fatalf("read record %d: %v", n, err)
		}
		dg, _ := got.Get("DAY")
		cg, _ := got.Get("CLOCK")
		sg, _ := got.Get("STAMP")
		if dg != d || cg != clock || sg != stamp {
			t.Fatalf("record %d: got (%v, %v, %v), want (%v, %v, %v)", n, dg, cg, sg, d, clock, stamp)
		}
	}

	if n, err := tbl.Insert(day(2000, 2, 29, 0), 12*time.Hour, day(2000, 2, 29, 23).Add(59*time.Minute+59_999_000_000), int32(7)); err != nil {
		t.Fatalf("valid row: %v", err)
	} else {
		wantDay(n, day(2000, 2, 29, 0), 12*time.Hour, day(2000, 2, 29, 23).Add(59*time.Minute+59_999_000_000))
	}
	if n, err := tbl.Insert(day(2000, 2, 29, 0), time.Duration(0), day(2000, 2, 29, 0), int32(7)); err != nil {
		t.Fatalf("leap day midnight: %v", err)
	} else {
		wantDay(n, day(2000, 2, 29, 0), time.Duration(0), day(2000, 2, 29, 0))
	}
	if n, err := tbl.Insert(day(1, 1, 1, 0), time.Duration(0), day(1, 1, 1, 0), int32(7)); err != nil {
		t.Fatalf("min day: %v", err)
	} else {
		wantDay(n, day(1, 1, 1, 0), time.Duration(0), day(1, 1, 1, 0))
	}
	if n, err := tbl.Insert(day(9999, 12, 31, 0), 86_399_999*time.Millisecond, day(9999, 12, 31, 23).Add(59*time.Minute+59_999_000_000), int32(7)); err != nil {
		t.Fatalf("max day: %v", err)
	} else {
		wantDay(n, day(9999, 12, 31, 0), 86_399_999*time.Millisecond, day(9999, 12, 31, 23).Add(59*time.Minute+59_999_000_000))
	}
	// A pre-1970 timestamp: the day count must be floored, not truncated
	// toward zero (daysSinceYear1 regression).
	pre1970 := day(1969, 12, 31, 23).Add(59*time.Minute + 59_999_000_000)
	if n, err := tbl.Insert(day(1969, 12, 31, 0), 12*time.Hour, pre1970, int32(7)); err != nil {
		t.Fatalf("pre-1970 row: %v", err)
	} else {
		wantDay(n, day(1969, 12, 31, 0), 12*time.Hour, pre1970)
	}

	expectErr(t, "day not midnight", row(day(2000, 2, 29, 12), time.Duration(0), day(2000, 2, 29, 0)), gopxlib.ErrInvalidValue)
	expectErr(t, "day year 10000", row(day(10000, 1, 1, 0), time.Duration(0), day(2000, 2, 29, 0)), gopxlib.ErrInvalidValue)
	expectErr(t, "day local time", func() error {
		loc, err := time.LoadLocation("America/New_York")
		if err != nil {
			t.Skip("no tzdata for America/New_York")
		}
		return row(time.Date(2000, 2, 29, 12, 0, 0, 0, loc), time.Duration(0), day(2000, 2, 29, 0))
	}(), gopxlib.ErrInvalidValue)
	expectErr(t, "clock past midnight", row(day(2000, 2, 29, 0), 86_400_000*time.Millisecond, day(2000, 2, 29, 0)), gopxlib.ErrInvalidValue)
	expectErr(t, "clock negative", row(day(2000, 2, 29, 0), -time.Millisecond, day(2000, 2, 29, 0)), gopxlib.ErrInvalidValue)
	expectErr(t, "clock sub-millisecond", row(day(2000, 2, 29, 0), 1500*time.Microsecond, day(2000, 2, 29, 0)), gopxlib.ErrInvalidValue)
	expectErr(t, "stamp year 10000", row(day(2000, 2, 29, 0), time.Duration(0), day(10000, 1, 1, 0)), gopxlib.ErrInvalidValue)
	stampErr := row(day(2000, 2, 29, 0), time.Duration(0), day(2000, 2, 29, 0).Add(time.Microsecond))
	expectErr(t, "stamp sub-millisecond", stampErr, gopxlib.ErrInvalidValue)
	if !strings.Contains(stampErr.Error(), "STAMP") {
		t.Fatalf("expected a STAMP error, got %v", stampErr)
	}

	// The five successful inserts changed the file; verify it is still
	// valid with the added records.
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	tbl2, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer tbl2.Close()
	if count, err := tbl2.Count(); err != nil || count != 15 {
		t.Fatalf("reopened count: got %d, %v; want 15 (10 + 5 inserts)", count, err)
	}
}

func TestUpdateValidatesChanges(t *testing.T) {
	tbl, p := openWriteCopy(t, "people.db")
	original := readFile(t, "testdata/people.db")

	expectErr(t, "valid change", tbl.Update(0, map[string]any{"NAME": "Nina"}), s10Boundary)
	expectErr(t, "NULL value", tbl.Update(1, map[string]any{"ID": nil}), s10Boundary)
	expectErr(t, "unknown field", tbl.Update(0, map[string]any{"NOPE": 1}), gopxlib.ErrInvalidValue)
	err := tbl.Update(0, map[string]any{"NOPE": 1})
	if !strings.Contains(err.Error(), "NOPE") {
		t.Fatalf("error names the unknown field: %v", err)
	}
	expectErr(t, "wrong type", tbl.Update(0, map[string]any{"NAME": int32(7)}), gopxlib.ErrInvalidValue)
	expectErr(t, "string too long", tbl.Update(0, map[string]any{"NAME": "ABCDEFGHIJKLMNOPQ"}), gopxlib.ErrInvalidValue)
	expectErr(t, "negative index", tbl.Update(-1, map[string]any{"NAME": "x"}), gopxlib.ErrOutOfRange)
	expectErr(t, "index out of range", tbl.Update(3, map[string]any{"NAME": "x"}), gopxlib.ErrOutOfRange)
	expectErr(t, "nil changes", tbl.Update(0, nil), gopxlib.ErrInvalidValue)
	expectErr(t, "empty changes", tbl.Update(0, map[string]any{}), gopxlib.ErrInvalidValue)

	assertUnchanged(t, p, original)
}

func TestDeleteValidatesIndex(t *testing.T) {
	tbl, p := openWriteCopy(t, "people.db")
	original := readFile(t, "testdata/people.db")

	expectErr(t, "negative index", tbl.Delete(-1), gopxlib.ErrOutOfRange)
	expectErr(t, "index out of range", tbl.Delete(3), gopxlib.ErrOutOfRange)
	expectErr(t, "valid index", tbl.Delete(1), s10Boundary)

	assertUnchanged(t, p, original)
}

func TestWriteRequiresWithWrite(t *testing.T) {
	p := writeCopy(t, readFile(t, "testdata/people.db"))
	original, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	tbl, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("open read-only: %v", err)
	}
	defer tbl.Close()

	expectErr(t, "insert", func() error { _, err := tbl.Insert(int32(13), "Ada"); return err }(), gopxlib.ErrReadOnly)
	expectErr(t, "update", tbl.Update(0, map[string]any{"NAME": "Nina"}), gopxlib.ErrReadOnly)
	expectErr(t, "delete", tbl.Delete(0), gopxlib.ErrReadOnly)

	assertUnchanged(t, p, original)
}

func TestWriteAfterCloseIsClosed(t *testing.T) {
	tbl, _ := openWriteCopy(t, "people.db")
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	var closed *gopxlib.Table
	expectErr(t, "insert on closed", func() error { _, err := tbl.Insert(int32(13), "Ada"); return err }(), gopxlib.ErrClosed)
	expectErr(t, "update on closed", tbl.Update(0, map[string]any{"NAME": "x"}), gopxlib.ErrClosed)
	expectErr(t, "delete on closed", tbl.Delete(0), gopxlib.ErrClosed)
	expectErr(t, "insert on nil", func() error { _, err := closed.Insert(int32(13), "Ada"); return err }(), gopxlib.ErrClosed)
}

func TestOpenForWriteMissingFile(t *testing.T) {
	_, err := gopxlib.Open(filepath.Join(t.TempDir(), "missing.db"), gopxlib.WithWrite())
	expectErr(t, "open missing file with WithWrite", err, fs.ErrNotExist)
}

// A copied Table shares the write gate and the underlying document: a
// write through one copy is visible through the other.
func TestTableCopySharesWriteGate(t *testing.T) {
	tbl, _ := openWriteCopy(t, "people.db")
	cp := *tbl
	n, err := cp.Insert(int32(1), "Ada")
	if err != nil {
		t.Fatalf("insert through copy: %v", err)
	}
	row, err := tbl.Read(n)
	if err != nil {
		t.Fatalf("read through original: %v", err)
	}
	id, _ := row.Get("ID")
	if id != int32(1) {
		t.Fatalf("record %d: got %v, want 1", n, id)
	}

	ro := openFixture(t, "people.db")
	rocp := *ro
	expectErr(t, "insert through read-only copy", func() error { _, err := rocp.Insert(int32(1), "Ada"); return err }(), gopxlib.ErrReadOnly)
}
