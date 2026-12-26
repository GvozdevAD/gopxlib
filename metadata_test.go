package gopxlib_test

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// patchCopy writes a byte-patched copy of the fixture to a fresh test
// directory and returns the copy's path. The fixture itself is only read.
func patchCopy(t *testing.T, src string, name string, patch func(b []byte)) string {
	t.Helper()
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	patch(raw)
	dst := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(dst, raw, 0o600); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
	return dst
}

func patchLE32(b []byte, off int, v uint32) {
	b[off] = byte(v)
	b[off+1] = byte(v >> 8)
	b[off+2] = byte(v >> 16)
	b[off+3] = byte(v >> 24)
}

func wantMetadata(t *testing.T, tbl *gopxlib.Table, want gopxlib.Metadata) gopxlib.Metadata {
	t.Helper()
	got, err := tbl.Metadata()
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if got != want {
		t.Fatalf("Metadata = %+v, want %+v", got, want)
	}
	count, err := tbl.Count()
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if got.NumRecords != count {
		t.Fatalf("NumRecords = %d, Count = %d", got.NumRecords, count)
	}
	fields, err := tbl.Fields()
	if err != nil {
		t.Fatalf("Fields: %v", err)
	}
	if got.NumFields != len(fields) {
		t.Fatalf("NumFields = %d, len(Fields) = %d", got.NumFields, len(fields))
	}
	return got
}

func TestMetadataPeople(t *testing.T) {
	tbl, err := gopxlib.Open("testdata/people.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tbl.Close()
	wantMetadata(t, tbl, gopxlib.Metadata{
		FormatVersion: 70,
		CodePage:      1252,
		SortOrder:     98,
		TableName:     "people.db",
		NumRecords:    3,
		NumFields:     2,
	})
}

func TestMetadataEmpty(t *testing.T) {
	tbl, err := gopxlib.Open("testdata/empty.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tbl.Close()
	wantMetadata(t, tbl, gopxlib.Metadata{
		FormatVersion: 70,
		CodePage:      1252,
		SortOrder:     98,
		TableName:     "empty.db",
		NumFields:     1,
	})
}

func TestMetadataNumbers(t *testing.T) {
	tbl, err := gopxlib.Open("testdata/numbers.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tbl.Close()
	wantMetadata(t, tbl, gopxlib.Metadata{
		FormatVersion: 70,
		CodePage:      1252,
		SortOrder:     98,
		TableName:     "numbers.db",
		NumRecords:    5,
		NumFields:     5,
	})
}

func TestMetadataRepeated(t *testing.T) {
	tbl, err := gopxlib.Open("testdata/people.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tbl.Close()
	m1, err := tbl.Metadata()
	if err != nil {
		t.Fatalf("first Metadata: %v", err)
	}
	m2, err := tbl.Metadata()
	if err != nil {
		t.Fatalf("second Metadata: %v", err)
	}
	if m1 != m2 {
		t.Fatalf("Metadata changed between calls: %+v then %+v", m1, m2)
	}
}

func TestMetadataClosed(t *testing.T) {
	tbl, err := gopxlib.Open("testdata/people.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	snap, err := tbl.Metadata()
	if err != nil {
		t.Fatalf("Metadata before Close: %v", err)
	}
	copy := *tbl // shares the same underlying handle
	if err := tbl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := copy.Metadata(); !errors.Is(err, gopxlib.ErrClosed) {
		t.Fatalf("Metadata on copy after Close = %v, want ErrClosed", err)
	}
	if _, err := (*gopxlib.Table)(nil).Metadata(); !errors.Is(err, gopxlib.ErrClosed) {
		t.Fatalf("Metadata on nil table = %v, want ErrClosed", err)
	}
	// The snapshot taken earlier stays available after Close.
	if snap.TableName != "people.db" || snap.NumRecords != 3 {
		t.Fatalf("snapshot after Close = %+v", snap)
	}
}

func TestMetadataConcurrentClose(t *testing.T) {
	tbl, err := gopxlib.Open("testdata/people.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	const workers = 8
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for range workers {
		wg.Go(func() {
			_, err := tbl.Metadata()
			results <- err
		})
	}
	if err := tbl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil && !errors.Is(err, gopxlib.ErrClosed) {
			t.Fatalf("concurrent Metadata = %v, want nil or ErrClosed", err)
		}
	}
}

// TestMetadataSortOrderHighByte pins the unsigned read of the sort order
// byte: 0xC0 in a signed-char read is -64 on this platform.
func TestMetadataSortOrderHighByte(t *testing.T) {
	// pxlib's TPxHeader: sortOrder is the single byte at 0x29 of the
	// Paradox base header.
	src := patchCopy(t, "testdata/people.db", "sortorder.db", func(b []byte) {
		b[0x29] = 0xC0
	})
	tbl, err := gopxlib.Open(src)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tbl.Close()
	got, err := tbl.Metadata()
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if got.SortOrder != 0xC0 {
		t.Fatalf("SortOrder = %d, want 192 (0xC0)", got.SortOrder)
	}
	if got.TableName != "people.db" || got.NumRecords != 3 || got.NumFields != 2 {
		t.Fatalf("patched snapshot disturbed other fields: %+v", got)
	}
}

// TestMetadataAutoIncCounter pins the raw counter through a patched copy:
// 16777217 (0x01000001) is not exactly representable in a 24-bit float
// mantissa round trip, so a float-based read would yield 16777216.
func TestMetadataAutoIncCounter(t *testing.T) {
	// pxlib's TPxHeader: autoInc is the 4-byte little-endian value at
	// byte 0x49 of the Paradox base header.
	src := patchCopy(t, "testdata/people.db", "autoinc.db", func(b []byte) {
		patchLE32(b, 0x49, 16777217)
	})
	tbl, err := gopxlib.Open(src)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tbl.Close()
	got, err := tbl.Metadata()
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if got.AutoIncCounter != 16777217 {
		t.Fatalf("AutoIncCounter = %d, want 16777217", got.AutoIncCounter)
	}
	if got.TableName != "people.db" || got.NumRecords != 3 || got.NumFields != 2 {
		t.Fatalf("patched snapshot disturbed other fields: %+v", got)
	}
}
