package gopxlib_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// editEncodingSample changes only a temporary copy. These offsets are specific
// to the starter people.db. The first and last records are left unchanged.
func editEncodingSample(t *testing.T, page uint16, field, second string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "people.db"))
	if err != nil {
		t.Fatal(err)
	}
	const value = 2048 + 6 + 20 + 4
	if len(b) != 4096 || binary.LittleEndian.Uint16(b[:2]) != 20 ||
		binary.LittleEndian.Uint16(b[2:4]) != 2048 ||
		string(b[0x18d:0x195]) != "ID\x00NAME\x00" ||
		string(b[value:value+6]) != "Boris\x00" {
		t.Fatal("unexpected layout of the starter people.db")
	}
	if len(field) > 4 || len(second) > 16 {
		t.Fatal("bad test data")
	}
	binary.LittleEndian.PutUint16(b[0x6a:0x6c], page)
	clear(b[0x190:0x194])
	copy(b[0x190:0x194], field)
	cell := b[value : value+16]
	clear(cell)
	copy(cell, second)
	path := filepath.Join(t.TempDir(), "sample.db")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func openEncodingSample(t *testing.T, path string, options ...gopxlib.Option) *gopxlib.Table {
	t.Helper()
	tab, err := gopxlib.Open(path, options...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := tab.Close(); err != nil {
			t.Error(err)
		}
	})
	return tab
}

func checkEncodingCell(t *testing.T, tab *gopxlib.Table, i int, name, want string) {
	t.Helper()
	row, err := tab.Read(i)
	if err != nil {
		t.Fatalf("Read(%d) failed: %v", i, err)
	}
	if got, ok := row.Get(name); !ok || got != want {
		t.Fatalf("Read(%d).Get(%q) = (%#v, %v), want (%q, true)", i, name, got, ok, want)
	}
}

func TestEncodingUndefinedByteStopsRowsAtSecondRecord(t *testing.T) {
	// All undefined positions in these two charmap tables in x/text v0.45.0.
	for _, tc := range []struct {
		page uint16
		bad  byte
	}{
		{1251, 0x98}, {1252, 0x81}, {1252, 0x8d},
		{1252, 0x8f}, {1252, 0x90}, {1252, 0x9d},
	} {
		t.Run(fmt.Sprintf("cp%d/0x%02X", tc.page, tc.bad), func(t *testing.T) {
			path := editEncodingSample(t, tc.page, "NAME", string([]byte{'A', tc.bad, 'Z'}))
			tab := openEncodingSample(t, path)
			if _, err := tab.Read(1); !errors.Is(err, gopxlib.ErrUndecodable) {
				t.Fatalf("Read(1) error = %v, want ErrUndecodable", err)
			}
			seen := 0
			for row, err := range tab.Rows() {
				switch seen {
				case 0:
					if err != nil {
						t.Fatalf("first row: %v", err)
					}
					if got, ok := row.Get("NAME"); !ok || got != "Ada" {
						t.Fatalf("first NAME = (%#v, %v), want (Ada, true)", got, ok)
					}
				case 1:
					if !errors.Is(err, gopxlib.ErrUndecodable) {
						t.Fatalf("second yield error = %v, want ErrUndecodable", err)
					}
				default:
					t.Fatal("Rows continued past the decoding error")
				}
				seen++
			}
			if seen != 2 {
				t.Fatalf("got %d yields, want one row and one error", seen)
			}
			// Only the iterator stops. Random access to the next record still works.
			checkEncodingCell(t, tab, 2, "NAME", "Clara")
		})
	}
}

func TestInsertRejectsReplacementChar(t *testing.T) {
	// U+FFFD is the rune an unmapped byte would suggest, but none of the
	// supported pages encodes it back, so every page must reject it with
	// ErrUndecodable instead of replacing it (see TestEncodingUndefinedByteStopsRowsAtSecondRecord
	// for the decode side of the same set of positions).
	original := readFile(t, "testdata/people.db")
	for _, enc := range []string{"cp850", "cp866", "cp1251", "cp1252"} {
		t.Run(enc, func(t *testing.T) {
			tbl, p := openWriteCopy(t, "people.db", gopxlib.WithEncoding(enc))
			_, err := tbl.Insert(int32(1), "A\uFFFDZ")
			expectErr(t, "insert U+FFFD", err, gopxlib.ErrUndecodable)
			if n, err := tbl.Count(); err != nil || n != 3 {
				t.Fatalf("Count after rejected insert = %d, %v; want 3", n, err)
			}
			if err := tbl.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
			assertUnchanged(t, p, original)
			// The copy stays openable read-only with the original content.
			ro := openEncodingSample(t, p)
			if n, err := ro.Count(); err != nil || n != 3 {
				t.Fatalf("reopened count = %d, %v; want 3", n, err)
			}
			checkEncodingCell(t, ro, 0, "NAME", "Ada")
			checkEncodingCell(t, ro, 2, "NAME", "Clara")
		})
	}
}

func TestEncodingValidUTF8BytesStillUseChosenCodePage(t *testing.T) {
	// D0 A2 is also a valid UTF-8 letter (Т). It represents two characters
	// under either single-byte code page, so utf8.ValidString is no shortcut.
	path := editEncodingSample(t, 1251, "NAME", "\xd0\xa2")
	header := openEncodingSample(t, path)
	explicit := openEncodingSample(t, path, gopxlib.WithEncoding("cp866"))
	checkEncodingCell(t, header, 1, "NAME", "Рў")
	checkEncodingCell(t, explicit, 1, "NAME", "╨в")
	checkEncodingCell(t, header, 1, "NAME", "Рў")
}

func TestEncodingUnknownNonzeroPageRequiresChoiceForNonASCII(t *testing.T) {
	for _, page := range []uint16{9999, 65001} {
		t.Run(fmt.Sprintf("cp%d", page), func(t *testing.T) {
			path := editEncodingSample(t, page, "NAME", "\xd0\xa2")
			tab := openEncodingSample(t, path)
			checkEncodingCell(t, tab, 0, "NAME", "Ada")
			if _, err := tab.Read(1); !errors.Is(err, gopxlib.ErrUndecodable) {
				t.Fatalf("Read(1) with unknown page and non-ASCII text: got %v, want ErrUndecodable", err)
			}
			chosen := openEncodingSample(t, path, gopxlib.WithEncoding("windows-1251"))
			checkEncodingCell(t, chosen, 1, "NAME", "Рў")
		})
	}
}

func TestEncodingInvalidFieldNameCanBeOverriddenSeparately(t *testing.T) {
	// 98 is undefined in Windows-1251, but is Ш in CP866.
	path := editEncodingSample(t, 1251, "\x98ABC", "\xcf\xf0\xe8\xe2\xe5\xf2")
	tab, err := gopxlib.Open(path)
	if tab != nil {
		tab.Close()
		t.Fatal("Open accepted an undefined byte in the field name")
	}
	if !errors.Is(err, gopxlib.ErrUndecodable) {
		t.Fatalf("invalid field name: got %v, want ErrUndecodable", err)
	}
	fixed := openEncodingSample(t, path, gopxlib.WithFieldNameEncoding("cp866"))
	fields, err := fixed.Fields()
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != 2 || fields[1].Name != "ШABC" {
		t.Fatalf("Fields = %#v, want second name ШABC", fields)
	}
	checkEncodingCell(t, fixed, 1, "ШABC", "Привет")
}

func TestEncodingThreeByteRunesFillAnEntireAlphaField(t *testing.T) {
	for _, tc := range []struct {
		page      uint16
		raw, want string
	}{
		{850, "\xc4", "─"}, {866, "\xc4", "─"},
		{1251, "\x88", "€"}, {1252, "\x80", "€"},
	} {
		t.Run(fmt.Sprintf("cp%d", tc.page), func(t *testing.T) {
			path := editEncodingSample(t, tc.page, "NAME", strings.Repeat(tc.raw, 16))
			tab := openEncodingSample(t, path)
			checkEncodingCell(t, tab, 1, "NAME", strings.Repeat(tc.want, 16))
		})
	}
}

func TestOpenRejectsDuplicateFieldNamesWithErrOpen(t *testing.T) {
	path := editEncodingSample(t, 1251, "ID", "test")
	tab, err := gopxlib.Open(path)
	if tab != nil {
		tab.Close()
		t.Fatal("Open accepted two fields named ID")
	}
	if !errors.Is(err, gopxlib.ErrOpen) {
		t.Fatalf("Open with duplicate field names: got %v, want ErrOpen", err)
	}
}

func TestOpenRejectsNilOption(t *testing.T) {
	tab, err := gopxlib.Open(filepath.Join("testdata", "people.db"), gopxlib.WithEncoding("cp866"), nil)
	if tab != nil {
		tab.Close()
		t.Fatal("Open accepted a nil option")
	}
	if !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("Open with nil option: got %v, want fs.ErrInvalid", err)
	}
}
