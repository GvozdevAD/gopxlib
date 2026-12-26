package gopxlib_test

import (
	"bytes"
	"testing"

	gopxlib "github.com/GvozdevAD/gopxlib"
)

// The Paradox integer format keeps the sign in the top bit of the first
// byte: a nonnegative value v is stored as v with that bit set, a negative
// value as the complement of its magnitude with the bit clear. Consequences
// pinned here:
//
//   - the most negative int16/int32 are not representable (they would be
//     all-zero bytes), so Insert rejects them;
//   - a stored all-zero field is NULL;
//   - a stored 0x8000 (Short) or 0x80000000 (Long) is the encoding of
//     zero: it must read back as 0, not NULL and not as a minimal
//     negative integer.
//
// These tests patch a copy of the fixture so that the zero encoding is
// present in the file, then verify the read result.

// TestReadLongZeroEncodingIsZeroNotNull patches record 0 of people.db so
// that its ID field (Long) holds 0x80000000, the format's encoding of
// zero, and verifies Read returns int32(0) for ID, not nil and not a
// negative value. All other records must be unchanged, and the file must
// not be modified by the read.
func TestReadLongZeroEncodingIsZeroNotNull(t *testing.T) {
	src := readFile(t, "testdata/people.db")

	// Anchor on the fixture layout: record 0 is ID=13 followed by NAME
	// "Ada". Fail loudly if the fixture is ever regenerated differently.
	i := bytes.Index(src, []byte{0x80, 0x00, 0x00, 0x0d})
	if i < 0 || !bytes.Equal(src[i+4:i+7], []byte("Ada")) {
		t.Fatal("people.db fixture changed: record 0 is no longer ID=13, NAME=Ada")
	}
	zero := append([]byte(nil), src...)
	zero[i+3] = 0 // 0x8000000d -> 0x80000000: zero in the Paradox format
	path := writeCopy(t, zero)
	before := readFile(t, path)

	tbl, err := gopxlib.Open(path)
	if err != nil {
		t.Fatalf("open patched copy: %v", err)
	}

	row := getRow(t, tbl, 0)
	raw, ok := row.Get("ID")
	if !ok {
		t.Fatal("record 0 ID is not part of the row")
	}
	id, ok := raw.(int32)
	if !ok {
		t.Fatalf("record 0 ID: got %T (%v), want int32(0)", raw, raw)
	}
	if id != 0 {
		t.Fatalf("record 0 ID: stored 0x80000000 reads as %d, want 0 (zero, not NULL and not a minimal negative)", id)
	}
	if name, _ := row.Get("NAME"); name != "Ada" {
		t.Fatalf("record 0 NAME: got %v, want Ada", name)
	}

	// The other records must be unaffected by the patched byte.
	for index, want := range map[int]struct {
		id   int32
		name string
	}{1: {87, "Boris"}, 2: {50, "Clara"}} {
		row := getRow(t, tbl, index)
		raw, _ := row.Get("ID")
		if id, ok := raw.(int32); !ok || id != want.id {
			t.Fatalf("record %d ID: got %v, want %d", index, raw, want.id)
		}
		if name, _ := row.Get("NAME"); name != want.name {
			t.Fatalf("record %d NAME: got %v, want %v", index, name, want.name)
		}
	}

	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	after := readFile(t, path)
	if !bytes.Equal(before, after) {
		t.Fatal("reading the patched table modified the file")
	}
}

// TestReadShortZeroEncodingIsZeroNotNull is the Short counterpart: record
// 4 of numbers.db has its S field (Short) patched from 0xffff (32767) to
// 0x8000, the format's encoding of zero, and must read back as int16(0).
func TestReadShortZeroEncodingIsZeroNotNull(t *testing.T) {
	src := readFile(t, "testdata/numbers.db")

	// Anchor on record 4: S=32767 (0xffff), L=2147483647 (0xffffffff),
	// A=3. Fail loudly if the fixture is ever regenerated differently.
	anchor := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x80, 0x00, 0x00, 0x03}
	i := bytes.Index(src, anchor)
	if i < 0 {
		t.Fatal("numbers.db fixture changed: record 4 is no longer S=32767, L=2147483647, A=3")
	}
	zero := append([]byte(nil), src...)
	zero[i] = 0x80
	zero[i+1] = 0x00 // 0xffff -> 0x8000: zero in the Paradox format
	path := writeCopy(t, zero)
	before := readFile(t, path)

	tbl, err := gopxlib.Open(path)
	if err != nil {
		t.Fatalf("open patched copy: %v", err)
	}

	// Records 0-3 are untouched and must still read as before.
	for index, w := range numbersRecords[:4] {
		checkNumericRow(t, getRow(t, tbl, index), w)
	}

	// Record 4: the patched Short field reads as zero (present, not NULL),
	// everything else is unchanged.
	w := numbersRecords[4]
	w.s = int16(0)
	checkNumericRow(t, getRow(t, tbl, 4), w)

	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	after := readFile(t, path)
	if !bytes.Equal(before, after) {
		t.Fatal("reading the patched table modified the file")
	}
}
