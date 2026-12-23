package gopxlib_test

import (
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// people.db has one block with a six-byte block header and three records.
func peoplePrefix(t *testing.T, lastBytes int) *gopxlib.Table {
	t.Helper()
	data := readFile(t, "testdata/people.db")
	order := binary.LittleEndian
	if len(data) != 4096 || order.Uint16(data) != 20 || order.Uint16(data[2:]) != 2048 ||
		order.Uint32(data[6:]) != 3 || string(data[2098:2103]) != "Clara" {
		t.Fatal("expected the three-record people.db fixture")
	}
	end := 2048 + 6 + 2*20 + lastBytes
	tbl, err := gopxlib.Open(writeCopy(t, data[:end]))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := tbl.Close(); err != nil {
			t.Error(err)
		}
	})
	return tbl
}

func TestReadRejectsMissingLastRecord(t *testing.T) {
	_, err := peoplePrefix(t, 0).Read(2)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("missing record 2: got %v, want unexpected EOF", err)
	}
}

func TestRowsStopsAtPartialLastRecord(t *testing.T) {
	tbl := peoplePrefix(t, 7) // ID and the first three bytes of Clara.
	var got []int32
	for row, err := range tbl.Rows() {
		if err != nil {
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("partial row: %v", err)
			}
			got = append(got, -1) // Error marker outside the IDs in people.db.
			continue
		}
		got = append(got, idsOf(t, row)...)
	}
	if !slices.Equal(got, []int32{13, 87, -1}) {
		t.Fatalf("got events %v, want IDs 13, 87 and one unexpected EOF", got)
	}
}

func TestReadAcceptsCompleteRecordAtEOF(t *testing.T) {
	row, err := peoplePrefix(t, 20).Read(2)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := row.Get("NAME"); !ok || v != "Clara" {
		t.Fatalf("last complete record: got %v, want Clara", v)
	}
}
