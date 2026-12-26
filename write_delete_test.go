package gopxlib_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// Record deletion is a destructive operation, so the delete scenarios
// in this file run only when explicitly enabled:
// GOPXLIB_DELETE_OK=1 go test -run TestDeleteAcceptance.
func deleteGate(t *testing.T) {
	t.Helper()
	if os.Getenv("GOPXLIB_DELETE_OK") != "1" {
		t.Skip("delete not executed: awaiting explicit permission to run record deletions")
	}
}

// A delete request on an empty table is rejected before any pxlib
// write call, and the file must stay byte-identical.
func TestDeleteEmptyTable(t *testing.T) {
	tbl, p := openWriteCopy(t, "empty.db")
	original := readFile(t, "testdata/empty.db")

	err := tbl.Delete(0)
	expectErr(t, "delete on empty table", err, gopxlib.ErrOutOfRange)
	if !strings.Contains(err.Error(), "0 of 0") {
		t.Fatalf("error names the count: %v", err)
	}
	assertUnchanged(t, p, original)
}

// Deleting the only record of its data block is rejected before the
// pxlib call — pxlib 0.6.10 px_delete_data_from_block would store
// addDataSize = -recordsize and corrupt the block header — and the file
// must stay byte-identical.
func TestDeleteRejectsEmptyingBlock(t *testing.T) {
	tbl, p := openWriteCopy(t, "empty.db")
	if _, err := tbl.Insert(int32(1)); err != nil {
		t.Fatalf("insert into empty table: %v", err)
	}
	afterInsert, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	err = tbl.Delete(0)
	expectErr(t, "delete the sole record of a block", err, gopxlib.ErrUnsupported)
	if !strings.Contains(err.Error(), "data block") {
		t.Fatalf("error names the block limitation: %v", err)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, afterInsert) {
		t.Fatal("the file changed after a rejected delete of the sole record")
	}
	if count, err := tbl.Count(); err != nil || count != 1 {
		t.Fatalf("count after the rejected delete: got %d, %v; want 1", count, err)
	}
}

// peopleDeleteImage returns the expected byte-exact file after deleting
// the record at block position pos (0-based) from the 3-record people.db
// fixture (verified layout): header numRecords as LE32 at offset 6, one
// data block at 2048 with a 6-byte header whose last two bytes are
// addDataSize, 20-byte records (int32 ID + 16-byte Alpha) at 2054, 2074,
// 2094. px_delete_data_from_block (pxb_px_head.c) decrements addDataSize
// by one record, and unless the last record was deleted it copies the
// record after the deleted one into its slot; the freed tail slot keeps
// its old bytes. PX_delete_record rewrites the file header with the
// decremented numRecords.
func peopleDeleteImage(t *testing.T, src []byte, pos int) []byte {
	t.Helper()
	const (
		numRecOff = 6
		blockHead = 2048
		recSize   = 20
	)
	if len(src) != 4096 {
		t.Fatalf("people.db size changed: got %d, want 4096", len(src))
	}
	first := blockHead + 6
	if binary.LittleEndian.Uint16(src[first-2:first]) != (3-1)*recSize {
		t.Fatal("people.db fixture changed: the block does not hold 3 records")
	}
	want := append([]byte(nil), src...)
	binary.LittleEndian.PutUint32(want[numRecOff:numRecOff+4], 2)
	binary.LittleEndian.PutUint16(want[first-2:first], (2-1)*recSize)
	if pos != 2 {
		from := first + (pos+1)*recSize
		to := first + pos*recSize
		copy(want[to:to+recSize], src[from:from+recSize])
	}
	return want
}

// assertDeleteImage compares the file with the delete image byte for
// byte, except bytes 96..99: pxlib's put_px_head (pxb_px_head.c) rewrites
// the header's fileUpdateTime field with time(NULL) on every header
// write, a timestamp the test cannot predict. Everything else must match
// exactly.
func assertDeleteImage(t *testing.T, p string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("%s size: got %d, want %d", p, len(got), len(want))
	}
	for i := range got {
		if i >= 96 && i < 100 {
			continue // fileUpdateTime, rewritten by pxlib
		}
		if got[i] != want[i] {
			t.Fatalf("%s byte %d: got %02x, want %02x (delete image mismatch)", p, i, got[i], want[i])
		}
	}
}

// The O1–O9 delete scenarios, on disposable copies only.
func TestDeleteAcceptance(t *testing.T) {
	deleteGate(t)

	t.Run("O1 middle record", func(t *testing.T) {
		src := readFile(t, "testdata/people.db")
		tbl, p := openWriteCopy(t, "people.db")
		if err := tbl.Delete(1); err != nil {
			t.Fatalf("delete record 1: %v", err)
		}
		if count, err := tbl.Count(); err != nil || count != 2 {
			t.Fatalf("count: got %d, %v; want 2", count, err)
		}
		row := getRow(t, tbl, 0)
		fieldVal(t, row, "ID", int32(13))
		fieldVal(t, row, "NAME", "Ada")
		// The record after the deleted one shifts to its position: Clara
		// is now at index 1, not 2.
		row = getRow(t, tbl, 1)
		fieldVal(t, row, "ID", int32(50))
		fieldVal(t, row, "NAME", "Clara")
		// The persisted view is checked before Close: a failed flush after
		// the delete would only be masked by Close's own checked attempt,
		// so the file must already be correct here (an independent reader
		// would see the same bytes).
		assertDeleteImage(t, p, peopleDeleteImage(t, src, 1))
		if err := tbl.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		// The delete survives a reopen.
		tbl2, err := gopxlib.Open(p)
		if err != nil {
			t.Fatalf("reopen read-only: %v", err)
		}
		if count, err := tbl2.Count(); err != nil || count != 2 {
			t.Fatalf("reopened count: got %d, %v; want 2", count, err)
		}
		if err := tbl2.Close(); err != nil {
			t.Fatalf("close reopened table: %v", err)
		}
	})

	t.Run("O2 insert after delete", func(t *testing.T) {
		tbl, p := openWriteCopy(t, "people.db")
		if err := tbl.Delete(1); err != nil {
			t.Fatalf("delete record 1: %v", err)
		}
		// Single-block fixture: the freed space is at the end of the
		// packed block, so the new record takes the next free index.
		n, err := tbl.Insert(int32(99), "Zed")
		if err != nil {
			t.Fatalf("insert after delete: %v", err)
		}
		count, err := tbl.Count()
		if err != nil || count != 3 {
			t.Fatalf("count: got %d, %v; want 3", count, err)
		}
		if n != 2 {
			t.Fatalf("insert position: got %d, want 2 (Count after delete)", n)
		}
		for i, want := range []struct {
			id   int32
			name string
		}{
			{13, "Ada"}, {50, "Clara"}, {99, "Zed"},
		} {
			row := getRow(t, tbl, i)
			fieldVal(t, row, "ID", want.id)
			fieldVal(t, row, "NAME", want.name)
		}
		_ = p
	})

	t.Run("O3 single record", func(t *testing.T) {
		tbl, p := openWriteCopy(t, "empty.db")
		// empty.db has a single Long field (ID), so one value per insert.
		n, err := tbl.Insert(int32(1))
		if err != nil || n != 0 {
			t.Fatalf("insert into empty table: got (%d, %v), want (0, nil)", n, err)
		}
		// Deleting the only record of a block corrupts the block header in
		// pxlib 0.6.10, so it is rejected before the file is touched and
		// the table must stay fully usable.
		err = tbl.Delete(0)
		expectErr(t, "delete the single record", err, gopxlib.ErrUnsupported)
		if !strings.Contains(err.Error(), "data block") {
			t.Fatalf("error names the block limitation: %v", err)
		}
		if count, err := tbl.Count(); err != nil || count != 1 {
			t.Fatalf("count after rejected delete: got %d, %v; want 1", count, err)
		}
		row := getRow(t, tbl, 0)
		fieldVal(t, row, "ID", int32(1))
		// The table is still usable: the next insert reaches index 1.
		n, err = tbl.Insert(int32(2))
		if err != nil || n != 1 {
			t.Fatalf("insert after the rejected delete: got (%d, %v), want (1, nil)", n, err)
		}
		row = getRow(t, tbl, 1)
		fieldVal(t, row, "ID", int32(2))
		_ = p
	})

	t.Run("O4 last record", func(t *testing.T) {
		src := readFile(t, "testdata/people.db")
		tbl, p := openWriteCopy(t, "people.db")
		if err := tbl.Delete(2); err != nil {
			t.Fatalf("delete record 2: %v", err)
		}
		if count, err := tbl.Count(); err != nil || count != 2 {
			t.Fatalf("count: got %d, %v; want 2", count, err)
		}
		row := getRow(t, tbl, 0)
		fieldVal(t, row, "ID", int32(13))
		row = getRow(t, tbl, 1)
		fieldVal(t, row, "ID", int32(87))
		// Last record of the block: no repack, only the header and the
		// block's addDataSize change.
		assertDeleteImage(t, p, peopleDeleteImage(t, src, 2))
		if err := tbl.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
	})

	t.Run("O5 BCD table", func(t *testing.T) {
		// Delete does not re-encode any field (pxlib shifts the raw
		// record bytes), so a table with BCD fields is not rejected and
		// the neighbours keep their exact stored values.
		src := readFile(t, "testdata/amounts.db")
		tbl, p := openWriteCopy(t, "amounts.db")
		if err := tbl.Delete(2); err != nil {
			t.Fatalf("delete record 2 of a BCD table: %v", err)
		}
		if count, err := tbl.Count(); err != nil || count != 4 {
			t.Fatalf("count: got %d, %v; want 4", count, err)
		}
		for i, srcIndex := range []int{0, 1, 3, 4} {
			checkAmountRecord(t, getRow(t, tbl, i), srcIndex)
		}
		// The file does not shrink: pxlib never releases the data block.
		if got, err := os.ReadFile(p); err != nil || len(got) != len(src) {
			t.Fatalf("file size: got %d, %v; want %d (unchanged)", len(got), err, len(src))
		}
	})

	t.Run("O6 reopen", func(t *testing.T) {
		tbl, p := openWriteCopy(t, "people.db")
		cp := *tbl
		if err := tbl.Delete(1); err != nil {
			t.Fatalf("delete record 1: %v", err)
		}
		// The change is visible through a copy of the Table before Close.
		row := getRow(t, &cp, 1)
		fieldVal(t, row, "ID", int32(50))
		if err := tbl.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		tbl2, err := gopxlib.Open(p)
		if err != nil {
			t.Fatalf("reopen read-only: %v", err)
		}
		if count, err := tbl2.Count(); err != nil || count != 2 {
			t.Fatalf("reopened count: got %d, %v; want 2", count, err)
		}
		row = getRow(t, tbl2, 0)
		fieldVal(t, row, "ID", int32(13))
		fieldVal(t, row, "NAME", "Ada")
		row = getRow(t, tbl2, 1)
		fieldVal(t, row, "ID", int32(50))
		fieldVal(t, row, "NAME", "Clara")
		if err := tbl2.Close(); err != nil {
			t.Fatalf("close reopened table: %v", err)
		}
	})

	t.Run("O8 delete during rows", func(t *testing.T) {
		tbl, _ := openWriteCopy(t, "people.db")
		cp := *tbl
		var rows int
		var lastErr error
		var first gopxlib.Row
		for row, err := range tbl.Rows() {
			if err != nil {
				lastErr = err
				break
			}
			if rows == 0 {
				first = row // snapshot taken before the delete
			}
			rows++
			if rows == 1 {
				if err := cp.Delete(0); err != nil {
					t.Fatalf("delete during iteration: %v", err)
				}
			}
		}
		if rows != 1 {
			t.Fatalf("rows before the error: got %d, want 1", rows)
		}
		if !errors.Is(lastErr, gopxlib.ErrTableModified) {
			t.Fatalf("iteration error: got %v, want a single ErrTableModified", lastErr)
		}
		// The Row snapshot taken before the delete stays usable.
		fieldVal(t, first, "ID", int32(13))
		fieldVal(t, first, "NAME", "Ada")
	})

	t.Run("O9 independent reader", func(t *testing.T) {
		// The independent C reader (build/reader.c, built from the
		// bundled pxlib sources by build/build-reader.sh) prints the
		// header's numrecords, which must agree with the Go reader.
		reader := os.Getenv("GOPXLIB_READER")
		if reader == "" {
			dir := t.TempDir()
			reader = filepath.Join(dir, "reader")
			if out, err := exec.Command("sh", "build/build-reader.sh", dir).CombinedOutput(); err != nil {
				t.Fatalf("build the independent reader: %v\n%s", err, out)
			}
		}
		if _, err := os.Stat(reader); err != nil {
			t.Fatalf("independent reader %s is not present: %v", reader, err)
		}
		tbl, p := openWriteCopy(t, "people.db")
		if err := tbl.Delete(1); err != nil {
			t.Fatalf("delete record 1: %v", err)
		}
		// The independent reader is a separate process: it sees only what
		// has reached the file, so the check runs before Close, whose
		// own checked flush would otherwise mask a failed delete flush.
		out, err := exec.Command(reader, p).Output()
		if err != nil {
			t.Fatalf("independent reader: %v", err)
		}
		found := false
		for line := range strings.SplitSeq(string(out), "\n") {
			if strings.HasPrefix(line, "numrecords") {
				found = true
				n, perr := strconv.Atoi(strings.Fields(line)[1])
				if perr != nil || n != 2 {
					t.Fatalf("independent reader numrecords: got %q, %v; want 2", line, perr)
				}
				break
			}
		}
		if !found {
			t.Fatalf("independent reader output has no numrecords line: %q", out)
		}
		if err := tbl.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
	})
}
