package gopxlib_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// Insert performs a real write through PX_insert_record. The record
// number comes from pxlib; tests must use the returned number, not
// Count()-1, because pxlib may reuse a free position.

func TestInsertAppendsAndReadsBack(t *testing.T) {
	tbl, p := openWriteCopy(t, "people.db")
	n, err := tbl.Insert(int32(14), "Dana")
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if n != 3 {
		t.Fatalf("record number: got %d, want 3 (previous count)", n)
	}
	count, err := tbl.Count()
	if err != nil || count != 4 {
		t.Fatalf("count: got %d, %v; want 4", count, err)
	}
	row, err := tbl.Read(n)
	if err != nil {
		t.Fatalf("read inserted record: %v", err)
	}
	id, _ := row.Get("ID")
	name, _ := row.Get("NAME")
	if id != int32(14) || name != "Dana" {
		t.Fatalf("record %d: got (%v, %v), want (14, Dana)", n, id, name)
	}
	// The pre-existing records are untouched.
	row0, err := tbl.Read(0)
	if err != nil {
		t.Fatalf("read record 0: %v", err)
	}
	if id, _ := row0.Get("ID"); id != int32(13) {
		t.Fatalf("record 0 ID: got %v, want 13", id)
	}
	// The write survives Close and a fresh read-only open.
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	ro, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer ro.Close()
	if count, err := ro.Count(); err != nil || count != 4 {
		t.Fatalf("reopened count: got %d, %v; want 4", count, err)
	}
	row, err = ro.Read(3)
	if err != nil {
		t.Fatalf("reopened read: %v", err)
	}
	if id, _ := row.Get("ID"); id != int32(14) {
		t.Fatalf("reopened record 3 ID: got %v, want 14", id)
	}
}

func TestInsertIntoEmptyTable(t *testing.T) {
	tbl, _ := openWriteCopy(t, "empty.db")
	n, err := tbl.Insert(int32(1))
	if err != nil {
		t.Fatalf("insert into empty table: %v", err)
	}
	if n != 0 {
		t.Fatalf("record number: got %d, want 0 for the first record", n)
	}
	count, err := tbl.Count()
	if err != nil || count != 1 {
		t.Fatalf("count: got %d, %v; want 1", count, err)
	}
	row, err := tbl.Read(0)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if id, _ := row.Get("ID"); id != int32(1) {
		t.Fatalf("ID: got %v, want 1", id)
	}
}

// The 2048-byte data blocks of people.db hold 102 records each; 200
// inserts over the existing 3 cross the block boundary and force pxlib to
// append a data block. Every inserted record must be readable both through
// the open table and after a reopen, and the record number pxlib returns
// must point at the inserted record.
func TestInsertCrossesBlockBoundary(t *testing.T) {
	tbl, p := openWriteCopy(t, "people.db")
	// The fixture ids (13, 87, 50) must not collide with the inserted
	// ids, so the inserted range starts above them.
	base := int32(1000)
	want := 200
	for i := range want {
		id := base + int32(i)
		n, err := tbl.Insert(id, fmt.Sprintf("rec%03d", i))
		if err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
		if n < 0 || n > i+3 {
			t.Fatalf("insert %d: record number %d is outside [0, %d]", i, n, i+3)
		}
		row, err := tbl.Read(n)
		if err != nil {
			t.Fatalf("read back insert %d at %d: %v", i, n, err)
		}
		idv, _ := row.Get("ID")
		name, _ := row.Get("NAME")
		if idv != id || name != fmt.Sprintf("rec%03d", i) {
			t.Fatalf("insert %d at %d: got (%v, %v), want (%d, rec%03d)", i, n, idv, name, id, i)
		}
	}
	count, err := tbl.Count()
	if err != nil || count != 3+want {
		t.Fatalf("count: got %d, %v; want %d", count, err, 3+want)
	}
	// Spot-check across both blocks.
	for _, pos := range []int{0, 101, 102, count - 1} {
		row, err := tbl.Read(pos)
		if err != nil {
			t.Fatalf("read %d: %v", pos, err)
		}
		id, _ := row.Get("ID")
		if pos == 0 {
			if id != int32(13) {
				t.Fatalf("record 0: got %v, want 13", id)
			}
		} else if id, _ := row.Get("ID"); id.(int32) < 0 {
			t.Fatalf("record %d: got %v, want a non-negative insert id", pos, id)
		}
	}
	// Reopen and read every record back.
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	ro, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer ro.Close()
	if count, err := ro.Count(); err != nil || count != 3+want {
		t.Fatalf("reopened count: got %d, %v; want %d", count, err, 3+want)
	}
	seen := make(map[int32]int, count)
	for i := range count {
		row, err := ro.Read(i)
		if err != nil {
			t.Fatalf("reopened read %d: %v", i, err)
		}
		id, _ := row.Get("ID")
		seen[id.(int32)]++
	}
	// The three fixture records plus the 200 inserted ids, no duplicates
	// from the inserted set.
	for _, wantID := range []int32{13, 87, 50} {
		if seen[wantID] != 1 {
			t.Fatalf("reopened: id %d appears %d times, want 1", wantID, seen[wantID])
		}
	}
	for i := range want {
		id := base + int32(i)
		if seen[id] != 1 {
			t.Fatalf("reopened: inserted id %d appears %d times, want 1", id, seen[id])
		}
	}
}

func TestInsertNullFieldsRoundTrip(t *testing.T) {
	tbl, _ := openWriteCopy(t, "people.db")
	n, err := tbl.Insert(nil, nil)
	if err != nil {
		t.Fatalf("all-NULL insert: %v", err)
	}
	row, err := tbl.Read(n)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	// NULL reads back as (nil, true); a missing field would be (nil, false).
	if id, ok := row.Get("ID"); !ok || id != nil {
		t.Fatalf("ID: got (%v, %v), want (nil, true) for NULL", id, ok)
	}
	if name, ok := row.Get("NAME"); !ok || name != nil {
		t.Fatalf("NAME: got (%v, %v), want (nil, true) for NULL", name, ok)
	}
	// A NULL mixed with a stored value keeps its position.
	n, err = tbl.Insert(int32(7), nil)
	if err != nil {
		t.Fatalf("mixed insert: %v", err)
	}
	row, err = tbl.Read(n)
	if err != nil {
		t.Fatalf("read mixed: %v", err)
	}
	if id, _ := row.Get("ID"); id != int32(7) {
		t.Fatalf("mixed ID: got %v, want 7", id)
	}
	if name, ok := row.Get("NAME"); !ok || name != nil {
		t.Fatalf("mixed NAME: got (%v, %v), want (nil, true) for NULL", name, ok)
	}
}

// pxlib chooses the insert position by slot search over the data blocks
// in file order: it reuses the first free slot it finds, not the end of
// the table. This test builds exactly that state the way an external tool
// could leave it: after 100 inserts into people.db (103 records, block 1
// full) the block 1 addDataSize and the header count are shrunk so two
// slots in the early block are free. The next Insert must land in that
// free slot (a position below the old count), and the records after it
// must shift by one instead of being lost. A mutation "always append at
// the end" would return the old count and fail the position check.
func TestInsertReusesFreeSlotInEarlierBlock(t *testing.T) {
	tbl, p := openWriteCopy(t, "people.db")
	const inserts = 100
	const base = int32(1000)
	for i := range inserts {
		id := base + int32(i)
		if _, err := tbl.Insert(id, fmt.Sprintf("rec%03d", i)); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	src := readFile(t, p)
	// people.db layout: a 0x800-byte header, then 2048-byte data blocks
	// each led by a 6-byte block header (nextBlock, prevBlock,
	// addDataSize, all little-endian 16-bit). The record size is 20, so
	// a block holds 102 records and a block with k records stores
	// addDataSize (k-1)*20.
	const (
		headerCount = 6 // main header record count (LE32)
		block1Size  = 0x804
		block2Size  = 0x1004
	)
	if got := readLE32(src, headerCount); got != 103 {
		t.Fatalf("anchor: header count = %d, want 103 (fixture layout changed)", got)
	}
	if got := readLE16(src, block1Size); got != 101*20 {
		t.Fatalf("anchor: block 1 addDataSize = %d, want %d (102 records)", got, 101*20)
	}
	if got := readLE16(src, block2Size); got != 0 {
		t.Fatalf("anchor: block 2 addDataSize = %d, want 0 (1 record)", got)
	}

	// Free the two last slots of block 1 (records rec097 and rec098 are
	// logically removed, as after external tool operations) and retally
	// the header: 100 + 1 = 101 records.
	patchLE16(src, block1Size, 99*20)
	patchLE32(src, headerCount, 101)
	if err := os.WriteFile(p, src, 0o600); err != nil {
		t.Fatal(err)
	}
	const oldCount = 101

	tbl, err := gopxlib.Open(p, gopxlib.WithWrite())
	if err != nil {
		t.Fatalf("reopen with WithWrite: %v", err)
	}
	if count, err := tbl.Count(); err != nil || count != oldCount {
		t.Fatalf("count after patch: got %d, %v; want %d", count, err, oldCount)
	}
	// The block 2 record keeps its logical position.
	if id, _ := getRow(t, tbl, oldCount-1).Get("ID"); id != base+int32(inserts-1) {
		t.Fatalf("record %d: got %v, want %d", oldCount-1, id, base+int32(inserts-1))
	}

	// The insert must reuse the free slot in the early block: its position
	// is below the old count ("append at the end" would return oldCount).
	pos, err := tbl.Insert(int32(2000), "REUSE")
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if pos < 0 || pos >= oldCount {
		t.Fatalf("insert position: got %d, want a free-slot position below the old count %d", pos, oldCount)
	}
	// The inserted record is at pos; the block 2 record shifts by one.
	row := getRow(t, tbl, pos)
	if id, _ := row.Get("ID"); id != int32(2000) {
		t.Fatalf("record %d: got %v, want 2000", pos, id)
	}
	if name, _ := row.Get("NAME"); name != "REUSE" {
		t.Fatalf("record %d NAME: got %v, want REUSE", pos, name)
	}
	if id, _ := getRow(t, tbl, pos+1).Get("ID"); id != base+int32(inserts-1) {
		t.Fatalf("record %d: got %v, want the shifted record %d", pos+1, id, base+int32(inserts-1))
	}
	// The records before pos are untouched.
	if id, _ := getRow(t, tbl, 0).Get("ID"); id != int32(13) {
		t.Fatalf("record 0: want 13, got %v", id)
	}
	if id, _ := getRow(t, tbl, pos-1).Get("ID"); id != int32(base+int32(inserts-4)) {
		t.Fatalf("record %d: want %d, got %v", pos-1, base+int32(inserts-4), id)
	}
	if count, err := tbl.Count(); err != nil || count != oldCount+1 {
		t.Fatalf("count after insert: got %d, %v; want %d", count, err, oldCount+1)
	}
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Reopened read-only, the table is consistent and fully readable.
	ro, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer ro.Close()
	count, err := ro.Count()
	if err != nil || count != oldCount+1 {
		t.Fatalf("reopened count: got %d, %v; want %d", count, err, oldCount+1)
	}
	seen := make(map[int32]int, count)
	for i := range count {
		row, err := ro.Read(i)
		if err != nil {
			t.Fatalf("reopened read %d: %v", i, err)
		}
		id, _ := row.Get("ID")
		seen[id.(int32)]++
		if i == pos && id != int32(2000) {
			t.Fatalf("reopened record %d: got %v, want 2000", i, id)
		}
	}
	for _, want := range []int32{13, 87, 50, 2000, base + int32(inserts-1)} {
		if seen[want] != 1 {
			t.Fatalf("reopened: id %d appears %d times, want 1", want, seen[want])
		}
	}
	for i := range inserts - 3 { // rec000..rec096 survived in block 1
		id := base + int32(i)
		if seen[id] != 1 {
			t.Fatalf("reopened: inserted id %d appears %d times, want 1", id, seen[id])
		}
	}
}

func readLE16(b []byte, off int) int {
	return int(b[off]) | int(b[off+1])<<8
}

func readLE32(b []byte, off int) uint32 {
	return uint32(b[off]) | uint32(b[off+1])<<8 | uint32(b[off+2])<<16 | uint32(b[off+3])<<24
}

func patchLE16(b []byte, off int, v int) {
	b[off] = byte(v)
	b[off+1] = byte(v >> 8)
}

// A patched copy of numbers.db: the last field (Number, 8 bytes) becomes a
// Bytes field of the same width, so the write gate accepts it.
func bytesFieldTable(t *testing.T) (*gopxlib.Table, string) {
	t.Helper()
	data := readFile(t, "testdata/numbers.db")
	if data[0x80] != 0x06 {
		t.Fatalf("numbers.db fixture changed: field 4 type = %#x, want 0x06", data[0x80])
	}
	data[0x80] = 0x18 // pxfBytes
	p := filepath.Join(t.TempDir(), "bytes.db")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	tbl, err := gopxlib.Open(p, gopxlib.WithWrite())
	if err != nil {
		t.Fatalf("open bytes table with WithWrite: %v", err)
	}
	return tbl, p
}

func TestInsertBytesFieldRoundTrip(t *testing.T) {
	tbl, _ := bytesFieldTable(t)
	// Exact-width payload round-trips byte for byte.
	payload := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	n, err := tbl.Insert(int16(1), int32(2), int32(3), true, payload)
	if err != nil {
		t.Fatalf("insert bytes: %v", err)
	}
	row, err := tbl.Read(n)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	got, ok := row.Get("N")
	if !ok {
		t.Fatal("N: missing field")
	}
	if !reflect.DeepEqual(got, payload) {
		t.Fatalf("N: got %v, want %v", got, payload)
	}
	// An all-zero slice is a valid value, not a NULL.
	zeros := make([]byte, 8)
	n, err = tbl.Insert(int16(1), int32(2), int32(3), true, zeros)
	if err != nil {
		t.Fatalf("insert all-zero bytes: %v", err)
	}
	row, err = tbl.Read(n)
	if err != nil {
		t.Fatalf("read zeros: %v", err)
	}
	got, ok = row.Get("N")
	if !ok {
		t.Fatal("N: missing field")
	}
	if !reflect.DeepEqual(got, zeros) {
		t.Fatalf("N: got %v, want an 8-byte zero slice", got)
	}
}

func TestInsertRejectsBytesNull(t *testing.T) {
	tbl, p := bytesFieldTable(t)
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tbl.Insert(int16(1), int32(2), int32(3), true, nil)
	expectErr(t, "nil Bytes", err, gopxlib.ErrInvalidValue)
	assertUnchanged(t, p, before)
	// A wrong-length payload is still rejected as before.
	_, err = tbl.Insert(int16(1), int32(2), int32(3), true, []byte{1, 2, 3})
	expectErr(t, "short Bytes", err, gopxlib.ErrInvalidValue)
	assertUnchanged(t, p, before)
}

// A patched copy of numbers.db: the last field (Number, 8 bytes) becomes a
// Currency field of the same width.
func currencyFieldTable(t *testing.T) (*gopxlib.Table, string) {
	t.Helper()
	data := readFile(t, "testdata/numbers.db")
	if data[0x80] != 0x06 {
		t.Fatalf("numbers.db fixture changed: field 4 type = %#x, want 0x06", data[0x80])
	}
	data[0x80] = 0x05 // pxfCurrency
	p := filepath.Join(t.TempDir(), "currency.db")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	tbl, err := gopxlib.Open(p, gopxlib.WithWrite())
	if err != nil {
		t.Fatalf("open currency table with WithWrite: %v", err)
	}
	return tbl, p
}

func TestInsertCurrencyFieldRoundTrip(t *testing.T) {
	tbl, _ := currencyFieldTable(t)
	n, err := tbl.Insert(int16(1), int32(2), int32(3), true, -1.5)
	if err != nil {
		t.Fatalf("insert currency: %v", err)
	}
	row, err := tbl.Read(n)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got, _ := row.Get("N"); got != -1.5 {
		t.Fatalf("N: got %v, want -1.5", got)
	}
}

func TestInsertRejectsBCD(t *testing.T) {
	tbl, p := openWriteCopy(t, "amounts.db")
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// A fully valid BCD row is rejected: pxlib 0.6.10 would store the
	// wrong scale.
	_, err = tbl.Insert(int32(1), 0.25, []byte{1, 2, 3, 4, 5}, "12.3456", "0", []byte{0, 7})
	expectErr(t, "valid BCD row", err, gopxlib.ErrUnsupported)
	// A nil BCD is rejected by the same gate so the rule does not depend
	// on the value; the Bytes fields carry valid payloads so the BCD field
	// is the first rejection.
	_, err = tbl.Insert(int32(1), nil, []byte{0, 0, 0, 0, 0}, nil, nil, []byte{0, 0})
	expectErr(t, "nil BCD", err, gopxlib.ErrUnsupported)
	assertUnchanged(t, p, before)
}

// An inserted record must reach the file while the writer is still open:
// an independent read-only handle, with its own pxlib state and its own
// file-size snapshot taken at its open, sees the new count and record
// before the writer closes. This fails if the insert is left in pxlib's
// block cache instead of being flushed to the file.
func TestInsertVisibleToIndependentReader(t *testing.T) {
	cases := []struct {
		name      string
		fixture   string
		values    []any
		wantName  string
		wantCount int
	}{
		{"into existing block", "people.db", []any{int32(31), "Flo"}, "Flo", 4},
		{"into new block", "empty.db", []any{int32(7)}, "", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tbl, p := openWriteCopy(t, tc.fixture)
			n, err := tbl.Insert(tc.values...)
			if err != nil {
				t.Fatalf("insert: %v", err)
			}
			ro, err := gopxlib.Open(p)
			if err != nil {
				t.Fatalf("independent reader open: %v", err)
			}
			defer ro.Close()
			if count, err := ro.Count(); err != nil || count != tc.wantCount {
				t.Fatalf("independent reader count: got %d, %v; want %d", count, err, tc.wantCount)
			}
			row, err := ro.Read(n)
			if err != nil {
				t.Fatalf("independent reader read %d: %v", n, err)
			}
			if got, _ := row.Get("ID"); got != tc.values[0] {
				t.Fatalf("independent reader ID: got %v, want %v", got, tc.values[0])
			}
			if tc.wantName != "" {
				if got, _ := row.Get("NAME"); got != tc.wantName {
					t.Fatalf("independent reader NAME: got %v, want %v", got, tc.wantName)
				}
			}
		})
	}
}

// A modification through one copy of the table must end a running
// iteration with exactly one explicit error.
func TestRowsStopsWhenTableModified(t *testing.T) {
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
			if _, err := cp.Insert(int32(99), "Zed"); err != nil {
				t.Fatalf("insert during iteration: %v", err)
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
	if count, err := tbl.Count(); err != nil || count != 4 {
		t.Fatalf("count after: got %d, %v; want 4", count, err)
	}
}

// The generation counter must not trip a completed, unmodified iteration.
func TestRowsUnmodifiedIteration(t *testing.T) {
	tbl, _ := openWriteCopy(t, "people.db")
	if _, err := tbl.Insert(int32(21), "Eva"); err != nil {
		t.Fatalf("insert: %v", err)
	}
	rows := 0
	var lastErr error
	for _, err := range tbl.Rows() {
		if err != nil {
			lastErr = err
			break
		}
		rows++
	}
	if lastErr != nil {
		t.Fatalf("unmodified iteration errored: %v", lastErr)
	}
	if rows != 4 {
		t.Fatalf("rows: got %d, want 4", rows)
	}
}

// An explicit AutoInc value is stored as given and must not advance the
// header auto-increment counter: pxlib advances it only on a NULL insert,
// which this release rejects. The counter is patched to a nonzero value
// so that "not advanced" is a meaningful assertion (the fixture ships
// with counter 0).
func TestInsertExplicitAutoIncDoesNotMoveCounter(t *testing.T) {
	const counter = int32(999)
	src := patchCopy(t, "testdata/numbers.db", "autoinc_counter.db", func(b []byte) {
		// pxlib TPxHeader: autoInc is the little-endian 32-bit value at
		// byte 0x49 of the header.
		patchLE32(b, 0x49, uint32(counter))
	})
	tbl, err := gopxlib.Open(src, gopxlib.WithWrite())
	if err != nil {
		t.Fatalf("open with WithWrite: %v", err)
	}
	m0, err := tbl.Metadata()
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if m0.AutoIncCounter != counter {
		t.Fatalf("patched counter: got %d, want %d", m0.AutoIncCounter, counter)
	}
	// numbers.db on-disk order: S (Short), L (Long), A (AutoInc),
	// F (Logical), N (Number).
	n, err := tbl.Insert(int16(1), int32(2), int32(5), true, 0.5)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	m1, err := tbl.Metadata()
	if err != nil {
		t.Fatalf("Metadata after insert: %v", err)
	}
	if m1.AutoIncCounter != counter {
		t.Fatalf("counter after an explicit AutoInc insert: got %d, want %d (must not advance)",
			m1.AutoIncCounter, counter)
	}
	row, err := tbl.Read(n)
	if err != nil {
		t.Fatalf("read inserted record: %v", err)
	}
	if a, _ := row.Get("A"); a != int32(5) {
		t.Fatalf("record %d A: got %v, want 5 (the explicit value)", n, a)
	}
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	ro, err := gopxlib.Open(src)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer ro.Close()
	m2, err := ro.Metadata()
	if err != nil {
		t.Fatalf("Metadata after reopen: %v", err)
	}
	if m2.AutoIncCounter != counter {
		t.Fatalf("counter after reopen: got %d, want %d", m2.AutoIncCounter, counter)
	}
	if count, err := ro.Count(); err != nil || count != 6 {
		t.Fatalf("reopened count: got %d, %v; want 6", count, err)
	}
	row, err = ro.Read(n)
	if err != nil {
		t.Fatalf("reopen read: %v", err)
	}
	if a, _ := row.Get("A"); a != int32(5) {
		t.Fatalf("reopened record %d A: got %v, want 5", n, a)
	}
}
