package gopxlib_test

import (
	"encoding/binary"
	"errors"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// empty.db contains just its header. Dropping the last padding byte
// leaves the field names readable but violates the declared header size.
func TestOpenRejectsMissingHeaderByte(t *testing.T) {
	data := readFile(t, "testdata/empty.db")
	if len(data) < 120 || int(binary.LittleEndian.Uint16(data[2:4])) != len(data) || binary.LittleEndian.Uint32(data[6:10]) != 0 {
		t.Fatal("expected a header-only empty.db")
	}
	requireHeaderError(t, data[:len(data)-1])
	tbl, err := gopxlib.Open(writeCopy(t, data))
	if err != nil {
		t.Fatalf("complete header at EOF: %v", err)
	}
	defer tbl.Close()
	if count, err := tbl.Count(); err != nil || count != 0 {
		t.Fatalf("complete empty table: count=%d, err=%v", count, err)
	}
}

func TestOpenRejectsIncompleteDBHeader(t *testing.T) {
	data := readFile(t, "testdata/people.db")
	if len(data) < 2048 || binary.LittleEndian.Uint16(data[2:4]) != 2048 || data[57] != 12 {
		t.Fatal("unexpected people.db header")
	}
	for _, tc := range []struct {
		name string
		size int
	}{
		{"empty_file", 0},
		{"partial_length", 3},
		{"partial_base", 87},
		{"only_base", 88},
		{"partial_extended", 119},
		{"missing_schema", 120},
		{"missing_padding", 2047},
	} {
		t.Run(tc.name, func(t *testing.T) { requireHeaderError(t, data[:tc.size]) })
	}
}

func TestOpenRejectsDeclaredSizeBelowMinimum(t *testing.T) {
	for _, tc := range []struct {
		name string
		size uint16
	}{
		{"short_base", 87},
		{"short_extended", 119},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := readFile(t, "testdata/empty.db")
			if len(data) < 120 || data[4] != 2 || data[57] != 12 {
				t.Fatal("unexpected empty.db header")
			}
			binary.LittleEndian.PutUint16(data[2:4], tc.size)
			requireHeaderError(t, data)
		})
	}
}

func requireHeaderError(t *testing.T, data []byte) {
	t.Helper()
	tbl, err := gopxlib.Open(writeCopy(t, data))
	if tbl != nil {
		_ = tbl.Close()
		t.Fatalf("Open returned a table for an invalid header (file size %d)", len(data))
	}
	if !errors.Is(err, gopxlib.ErrOpen) {
		t.Fatalf("Open(%d bytes) returned %v, want ErrOpen", len(data), err)
	}
}
