package gopxlib_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

func largeAttachment() []byte {
	b := make([]byte, 5003)
	for i := range b {
		b[i] = byte(i*37 + 11)
	}
	b[0], b[2048], b[4096], b[len(b)-1] = 0, 0, 0, 0xff
	return b
}

var attachmentCases = []struct {
	id         int32
	note, data any
	tail       int16
}{
	{11, "Привет  ", []byte{0, 65, 0, 66, 255, 0}, 101},
	{22, nil, nil, -2},
	{33, "0123456789ABCDEF", []byte{0, 1, 0, 128, 255, 2, 3, 0}, 103},
	{44, "Привет из Paradox\r\nСтрока 2  ", []byte{
		0, 17, 34, 51, 68, 85, 102, 119, 136, 153, 170, 187, 204, 221, 238, 255,
		16, 33, 50, 67, 84, 101, 118, 135, 152, 169, 186, 203, 220, 237, 254, 15}, 104},
	{55, "Запись 0123456789", largeAttachment(), 105},
	{66, nil, []byte{0, 1, 2, 3, 0, 5, 255, 7, 0}, 106},
	{77, "ABC\x00D\r\n", nil, 107},
}

func attachmentPath(t *testing.T, b []byte, mb []byte, suffix string) string {
	t.Helper()
	base := filepath.Join(t.TempDir(), "Снимок.2026")
	if err := os.WriteFile(base+".DB", b, 0600); err != nil {
		t.Fatal(err)
	}
	if mb != nil {
		if err := os.WriteFile(base+suffix, mb, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return base + ".DB"
}

func openAttachment(t *testing.T, path string, opts ...gopxlib.Option) *gopxlib.Table {
	t.Helper()
	tbl, err := gopxlib.Open(path, opts...)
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

func checkAttachment(t *testing.T, row gopxlib.Row, i int) {
	t.Helper()
	w := attachmentCases[i]
	for _, c := range []struct {
		name  string
		value any
	}{
		{"ID", w.id}, {"NOTE", w.note}, {"DATA", w.data}, {"TAIL", w.tail},
	} {
		v, ok := row.Get(c.name)
		if !ok || !reflect.DeepEqual(v, c.value) {
			if want, yes := c.value.([]byte); yes {
				got, _ := v.([]byte)
				off := 0
				for off < len(got) && off < len(want) && got[off] == want[off] {
					off++
				}
				t.Errorf("row %d %s: got %T (%d bytes, found=%v), want []byte (%d bytes), first difference at %d", i, c.name, v, len(got), ok, len(want), off)
			} else {
				t.Errorf("row %d %s = (%#v [%T], %v), want (%#v [%T], true)", i, c.name, v, v, ok, c.value, c.value)
			}
		}
	}
	if v, ok := row.Get("UNKNOWN"); v != nil || ok {
		t.Errorf("unknown field returned (%v,%v)", v, ok)
	}
}

func TestBlobSchema(t *testing.T) {
	tbl := openFixture(t, "attachments.db")
	got, err := tbl.Fields()
	if err != nil {
		t.Fatal(err)
	}
	want := []gopxlib.Field{
		{Name: "ID", Kind: gopxlib.KindLong, RawType: 4, Size: 4},
		{Name: "NOTE", Kind: gopxlib.KindMemoBLOB, RawType: 0x0c, Size: 26},
		{Name: "DATA", Kind: gopxlib.KindBLOB, RawType: 0x0d, Size: 18},
		{Name: "TAIL", Kind: gopxlib.KindShort, RawType: 3, Size: 2},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Fields = %v, want %v", got, want)
	}
	if n, err := tbl.Count(); err != nil || n != len(attachmentCases) {
		t.Fatalf("Count = (%d, %v)", n, err)
	}
}

func TestBlobReadAndRows(t *testing.T) {
	db, mb := readFile(t, "testdata/attachments.db"), readFile(t, "testdata/attachments.mb")
	for _, suffix := range []string{".mb", ".MB"} {
		t.Run(suffix, func(t *testing.T) {
			path := attachmentPath(t, db, mb, suffix)
			tbl := openAttachment(t, path)
			for _, i := range []int{4, 0, 5, 3, 1, 2, 6, 4} {
				checkAttachment(t, getRow(t, tbl, i), i)
			}
			var rows []gopxlib.Row
			for r, err := range tbl.Rows() {
				if err != nil {
					t.Fatalf("row %d: %v", len(rows), err)
				}
				if len(rows) >= len(attachmentCases) {
					t.Fatal("extra row")
				}
				rows = append(rows, r)
			}
			if len(rows) != len(attachmentCases) {
				t.Fatalf("got %d rows", len(rows))
			}
			if err := tbl.Close(); err != nil {
				t.Fatal(err)
			}
			for i, r := range rows {
				checkAttachment(t, r, i)
			}
			if _, err := tbl.Read(0); !errors.Is(err, gopxlib.ErrClosed) {
				t.Fatalf("read after Close: %v", err)
			}
			if !bytes.Equal(db, readFile(t, path)) || !bytes.Equal(mb, readFile(t, strings.TrimSuffix(path, ".DB")+suffix)) {
				t.Fatal("input changed")
			}
		})
	}
}

func TestBlobGetReturnsIndependentCopies(t *testing.T) {
	tbl := openFixture(t, "attachments.db")
	for _, i := range []int{0, 3, 4, 5} {
		r := getRow(t, tbl, i)
		copyOfRow := r
		v, ok := r.Get("DATA")
		b, typed := v.([]byte)
		if !ok || !typed || len(b) < 2 {
			t.Fatalf("row %d DATA = %T (%v)", i, v, ok)
		}
		b[0] ^= 255
		b[len(b)-1] ^= 255
		checkAttachment(t, r, i)
		checkAttachment(t, copyOfRow, i)
		checkAttachment(t, getRow(t, tbl, i), i)
	}
}

func TestBlobInlineWithoutMBAndMissingExternal(t *testing.T) {
	path := attachmentPath(t, readFile(t, "testdata/attachments.db"), nil, "")
	tbl := openAttachment(t, path)
	for _, i := range []int{0, 1, 2, 6} {
		checkAttachment(t, getRow(t, tbl, i), i)
	}
	for _, i := range []int{3, 5} {
		if _, err := tbl.Read(i); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("Read(%d) = %v, want missing MB", i, err)
		}
	}
	seen := 0
	for r, err := range tbl.Rows() {
		switch {
		case seen < 3:
			if err != nil {
				t.Fatal(err)
			}
			checkAttachment(t, r, seen)
		case seen == 3:
			if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("external NOTE: %v", err)
			}
		default:
			t.Fatal("Rows continued past an error")
		}
		seen++
	}
	if seen != 4 {
		t.Fatalf("Rows yielded %d times, want three records and one error", seen)
	}
	checkAttachment(t, getRow(t, tbl, 6), 6)
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected files: %v, %v", entries, err)
	}
}

func TestBlobTruncatedMB(t *testing.T) {
	db, mb := readFile(t, "testdata/attachments.db"), readFile(t, "testdata/attachments.mb")
	if len(mb) != 16384 || mb[4096] != 3 || mb[8192] != 2 {
		t.Fatal("unexpected MB layout")
	}
	for _, tc := range []struct {
		name          string
		length, index int
	}{
		{"empty", 0, 3}, {"header", 16, 3}, {"type3_directory", 4200, 3},
		{"type3_payload", 4096 + 21*16 + 28, 3},
		{"aligned_but_incomplete_type2", 12288, 4},
		{"type2_last_byte_missing", 8192 + 9 + 5003 - 1, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := attachmentPath(t, db, mb[:tc.length], ".mb")
			tbl := openAttachment(t, path)
			checkAttachment(t, getRow(t, tbl, 0), 0)
			if _, err := tbl.Read(tc.index); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("Read(%d) = %v, want io.ErrUnexpectedEOF", tc.index, err)
			}
			checkAttachment(t, getRow(t, tbl, 6), 6)
		})
	}
}

func TestBlobBadReferences(t *testing.T) {
	for _, tc := range []struct {
		name  string
		index int
		edit  func([]byte, []byte)
	}{
		{"zero_pointer", 3, func(r, b []byte) { clear(r[20:24]) }},
		{"invalid_slot", 3, func(r, b []byte) { r[20] = 64 }},
		{"free_block", 3, func(r, b []byte) { b[4096] = 4 }},
		{"unknown_block", 3, func(r, b []byte) { b[4096] = 99 }},
		{"slot_overlaps_directory", 3, func(r, b []byte) { b[4096+12+63*5] = 1 }},
		{"slot_outside_block", 3, func(r, b []byte) { b[4096+12+63*5] = 255 }},
		{"wrong_size", 3, func(r, b []byte) { r[24]++ }},
		{"missing_single_marker", 4, func(r, b []byte) { r[38] = 0 }},
		{"wrong_block_length", 4, func(r, b []byte) { b[8192+3]++ }},
		{"wrong_block_count", 4, func(r, b []byte) { b[8192+1] = 1 }},
		{"size_outside_file", 4, func(r, b []byte) { binary.LittleEndian.PutUint32(r[42:46], 0xffffffff) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mb := readFile(t, "testdata/attachments.db"), readFile(t, "testdata/attachments.mb")
			if len(db) != 4096 || len(mb) != 16384 || db[0] != 50 || mb[4096] != 3 || mb[8192] != 2 {
				t.Fatal("unexpected fixture")
			}
			start := 2048 + 6 + tc.index*50
			tc.edit(db[start:start+50], mb)
			tbl := openAttachment(t, attachmentPath(t, db, mb, ".mb"))
			if _, err := tbl.Read(tc.index); err == nil || errors.Is(err, gopxlib.ErrUnsupported) || errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("damaged reference returned %v", err)
			}
			checkAttachment(t, getRow(t, tbl, 0), 0)
		})
	}
}

func TestBlobMemoUsesDataEncoding(t *testing.T) {
	tbl := openAttachment(t, "testdata/attachments.db", gopxlib.WithFieldNameEncoding("cp866"))
	checkAttachment(t, getRow(t, tbl, 3), 3)
	alt := openAttachment(t, "testdata/attachments.db", gopxlib.WithEncoding("windows-1252"))
	if v, ok := getRow(t, alt, 0).Get("NOTE"); !ok || v != "Ïðèâåò  " {
		t.Fatalf("override returned (%#v, %v)", v, ok)
	}
	db := readFile(t, "testdata/attachments.db")
	if len(db) != 4096 || db[2058] != 0xcf {
		t.Fatal("unexpected NOTE position")
	}
	db[2058] = 0x98 // Undefined in Windows-1251.
	broken := openAttachment(t, attachmentPath(t, db, nil, ""))
	if _, err := broken.Read(0); !errors.Is(err, gopxlib.ErrUndecodable) {
		t.Fatalf("bad NOTE: %v", err)
	}
	mb := readFile(t, "testdata/attachments.mb")
	// Row 3, slot 63. Keep its 16-byte DB prefix intact.
	const extra = 4096 + 21*16 + 20
	if len(mb) != 16384 || mb[4096+12+63*5] != 21 {
		t.Fatal("unexpected NOTE slot")
	}
	mb[extra] = 0x98
	external := openAttachment(t, attachmentPath(t, readFile(t, "testdata/attachments.db"), mb, ".mb"))
	if _, err := external.Read(3); !errors.Is(err, gopxlib.ErrUndecodable) {
		t.Fatalf("bad external NOTE: %v", err)
	}
}

func TestBlobShortDescriptor(t *testing.T) {
	for _, pos := range []int{0x7b, 0x7d} {
		db := readFile(t, "testdata/attachments.db")
		if len(db) != 4096 || db[0x7b] != 26 || db[0x7d] != 18 {
			t.Fatal("unexpected schema")
		}
		db[pos] = 9
		tbl := openAttachment(t, attachmentPath(t, db, nil, ""))
		if _, err := tbl.Read(0); err == nil || errors.Is(err, gopxlib.ErrUnsupported) {
			t.Errorf("undersized descriptor at %#x returned %v", pos, err)
		}
	}
}

func TestBlobConcurrentReadAndClose(t *testing.T) {
	tbl := openFixture(t, "attachments.db")
	other := *tbl
	saved := getRow(t, tbl, 4)
	start := make(chan struct{})
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			<-start
			r, err := tbl.Read(4)
			if errors.Is(err, gopxlib.ErrClosed) {
				return
			}
			if err != nil {
				t.Errorf("concurrent read: %v", err)
				return
			}
			checkAttachment(t, r, 4)
		})
	}
	close(start)
	err := other.Close()
	group.Wait()
	if err != nil {
		t.Fatal(err)
	}
	checkAttachment(t, saved, 4)
	if _, err := tbl.Read(4); !errors.Is(err, gopxlib.ErrClosed) {
		t.Fatalf("Read after Close on copy: %v", err)
	}
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
}
