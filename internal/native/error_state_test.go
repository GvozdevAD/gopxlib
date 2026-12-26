package native

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReadRecordReportsOwnErrorAfterEarlierFailure pins the bridge
// error-state rule: a failed call reports the reason pxlib logged for
// that call, not the first failure of the handle's life.
//
// The fixture copy claims 4 records in the header while the data block
// holds 3, imitating a file left by a foreign tool. PX_open succeeds and
// pxlib only warns about the count mismatch on stderr. The first failing
// read (999999) fails pxlib's range check; the second (3) passes it but
// the block holds no such record, so pxlib logs a different reason. The
// test exercises this package's ReadRecord, which passes the index
// straight to pxlib; the public Read clamps the index first, and the
// stale-vs-own reason is only distinguishable at this level.
func TestReadRecordReportsOwnErrorAfterEarlierFailure(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "testdata", "people.db"))
	if err != nil {
		t.Fatal(err)
	}
	// numRecords (LE32) is at offset 6; the fixture holds 3 records.
	if got := readLE32(src, 6); got != 3 {
		t.Fatalf("fixture numRecords: got %d, want 3", got)
	}
	src[6], src[7], src[8], src[9] = 4, 0, 0, 0

	p := filepath.Join(t.TempDir(), "people.db")
	if err := os.WriteFile(p, src, 0o600); err != nil {
		t.Fatal(err)
	}
	tbl, err := OpenTable(p)
	if err != nil {
		t.Fatalf("open patched copy: %v", err)
	}
	defer tbl.Close()

	const firstReason = "Record number out of range."
	const secondReason = "Could not find record in database."

	if _, err := tbl.ReadRecord(999999); err == nil {
		t.Fatal("read 999999: got no error")
	} else if !strings.Contains(err.Error(), firstReason) {
		t.Fatalf("first failure: got %q, want it to carry %q", err, firstReason)
	}

	if _, err := tbl.ReadRecord(3); err == nil {
		t.Fatal("read 3: got no error")
	} else if !strings.Contains(err.Error(), secondReason) {
		t.Fatalf("second failure: got %q, want it to carry its own reason %q, not the stale %q of the first call", err, secondReason, firstReason)
	}
}

func readLE32(b []byte, off int) uint32 {
	return uint32(b[off]) | uint32(b[off+1])<<8 | uint32(b[off+2])<<16 | uint32(b[off+3])<<24
}
