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

// S10 stage boundary: a fully validated record is reported with
// ErrUnsupported and the file must stay byte-identical. Once the pxlib
// write calls are wired (S11-S13) these expectations flip to real writes.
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
		if n != -1 {
			t.Fatalf("record number: got %d, want -1 (no write made)", n)
		}
		expectErr(t, "valid insert", err, s10Boundary)
	})
	t.Run("nulls", func(t *testing.T) {
		_, err := tbl.Insert(nil, nil)
		expectErr(t, "all-NULL insert", err, s10Boundary)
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
		_, err := tbl.Insert(int32(1), "ABCDEFGHIJKLMNOP") // 16
		expectErr(t, "16-char string in 16-char field", err, s10Boundary)
	})

	assertUnchanged(t, p, original)

	// A rune the selected code page cannot map must be rejected, not
	// replaced.
	tbl2, p2 := openWriteCopy(t, "people.db", gopxlib.WithEncoding("cp866"))
	_, err := tbl2.Insert(int32(1), "€")
	expectErr(t, "unmapped rune", err, gopxlib.ErrUndecodable)
	assertUnchanged(t, p2, original)
}

func TestInsertValidatesNumbers(t *testing.T) {
	tbl, p := openWriteCopy(t, "numbers.db")
	original := readFile(t, "testdata/numbers.db")

	row := func(s any, l, a any, f any, n any) error {
		_, err := tbl.Insert(s, l, a, f, n)
		return err
	}

	expectErr(t, "valid row", row(int16(-1), int32(2), int32(3), true, 0.5), s10Boundary)
	expectErr(t, "all NULL", row(nil, nil, nil, nil, nil), s10Boundary)
	expectErr(t, "int32 for Short", row(int32(1), int32(2), int32(3), true, 0.5), gopxlib.ErrInvalidValue)
	expectErr(t, "int16 for Long", row(int16(1), int16(2), int32(3), true, 0.5), gopxlib.ErrInvalidValue)
	expectErr(t, "float64 for AutoInc", row(int16(1), int32(2), float64(3), true, 0.5), gopxlib.ErrInvalidValue)
	expectErr(t, "int32 for Logical", row(int16(1), int32(2), int32(3), int32(1), 0.5), gopxlib.ErrInvalidValue)
	expectErr(t, "int32 for Number", row(int16(1), int32(2), int32(3), true, 3), gopxlib.ErrInvalidValue)
	expectErr(t, "NaN", row(int16(1), int32(2), int32(3), true, math.NaN()), gopxlib.ErrInvalidValue)
	expectErr(t, "+Inf", row(int16(1), int32(2), int32(3), true, math.Inf(1)), gopxlib.ErrInvalidValue)
	expectErr(t, "-Inf", row(int16(1), int32(2), int32(3), true, math.Inf(-1)), gopxlib.ErrInvalidValue)

	assertUnchanged(t, p, original)
}

func TestInsertValidatesAmounts(t *testing.T) {
	tbl, p := openWriteCopy(t, "amounts.db")
	original := readFile(t, "testdata/amounts.db")

	row := func(price any, data, exact, whole, tail any) error {
		_, err := tbl.Insert(int32(1), price, data, exact, whole, tail)
		return err
	}

	// ID Long(4), PRICE Currency(8), DATA Bytes(5), EXACT BCD scale 4,
	// WHOLE BCD scale 0, TAIL Bytes(2).
	expectErr(t, "valid row", row(0.25, []byte{1, 2, 3, 4, 5}, "12.3456", "0", []byte{0, 7}), s10Boundary)
	expectErr(t, "negative BCD", row(0.25, []byte{1, 2, 3, 4, 5}, "-12.3456", "-3", []byte{0, 7}), s10Boundary)
	expectErr(t, "BCD scale mismatch", row(0.25, []byte{1, 2, 3, 4, 5}, "12.345", "0", []byte{0, 7}), gopxlib.ErrInvalidValue)
	expectErr(t, "BCD too many digits", row(0.25, []byte{1, 2, 3, 4, 5}, "1234567890123456789012345678901.2345", "0", []byte{0, 7}), gopxlib.ErrInvalidValue)
	expectErr(t, "BCD exponent", row(0.25, []byte{1, 2, 3, 4, 5}, "1e2.0000", "0", []byte{0, 7}), gopxlib.ErrInvalidValue)
	expectErr(t, "BCD plus sign", row(0.25, []byte{1, 2, 3, 4, 5}, "+1.0000", "0", []byte{0, 7}), gopxlib.ErrInvalidValue)
	expectErr(t, "BCD empty", row(0.25, []byte{1, 2, 3, 4, 5}, "", "0", []byte{0, 7}), gopxlib.ErrInvalidValue)
	expectErr(t, "WHOLE with fraction", row(0.25, []byte{1, 2, 3, 4, 5}, "12.3456", "1.5", []byte{0, 7}), gopxlib.ErrInvalidValue)
	expectErr(t, "Bytes too short", row(0.25, []byte{1, 2, 3}, "12.3456", "0", []byte{0, 7}), gopxlib.ErrInvalidValue)
	expectErr(t, "Bytes too long", row(0.25, []byte{1, 2, 3, 4, 5, 6}, "12.3456", "0", []byte{0, 7}), gopxlib.ErrInvalidValue)
	expectErr(t, "Currency NaN", row(math.NaN(), []byte{1, 2, 3, 4, 5}, "12.3456", "0", []byte{0, 7}), gopxlib.ErrInvalidValue)
	expectErr(t, "NULL row", row(nil, nil, nil, nil, nil), s10Boundary)

	assertUnchanged(t, p, original)
}

func TestInsertValidatesTemporal(t *testing.T) {
	tbl, p := openWriteCopy(t, "temporal.db")
	original := readFile(t, "testdata/temporal.db")

	row := func(day, clock, stamp any) error {
		_, err := tbl.Insert(day, clock, stamp, int32(7))
		return err
	}

	day := func(y, m int, d, h int) time.Time { return time.Date(y, time.Month(m), d, h, 0, 0, 0, time.UTC) }

	expectErr(t, "valid row", row(day(2000, 2, 29, 0), 12*time.Hour, day(2000, 2, 29, 23).Add(59*time.Minute+59_999_000_000)), s10Boundary)
	expectErr(t, "leap day midnight", row(day(2000, 2, 29, 0), time.Duration(0), day(2000, 2, 29, 0)), s10Boundary)
	expectErr(t, "min day", row(day(1, 1, 1, 0), time.Duration(0), day(1, 1, 1, 0)), s10Boundary)
	expectErr(t, "max day", row(day(9999, 12, 31, 0), 86_399_999*time.Millisecond, day(9999, 12, 31, 23).Add(59*time.Minute+59_999_000_000)), s10Boundary)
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

	assertUnchanged(t, p, original)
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

// A copied Table shares the write gate, like every other resource.
func TestTableCopySharesWriteGate(t *testing.T) {
	tbl, _ := openWriteCopy(t, "people.db")
	cp := *tbl
	expectErr(t, "insert through copy", func() error { _, err := cp.Insert(int32(1), "Ada"); return err }(), s10Boundary)

	ro := openFixture(t, "people.db")
	rocp := *ro
	expectErr(t, "insert through read-only copy", func() error { _, err := rocp.Insert(int32(1), "Ada"); return err }(), gopxlib.ErrReadOnly)
}
