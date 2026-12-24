package gopxlib_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

func TestBlobWidthBelowDescriptor(t *testing.T) {
	for _, tc := range []struct {
		name string
		off  int
	}{{"NOTE", 0x7b}, {"DATA", 0x7d}} {
		for _, w := range []byte{0, 1, 9} {
			t.Run(tc.name+"_"+string('0'+rune(w)), func(t *testing.T) {
				b := readFile(t, "testdata/attachments.db")
				if len(b) != 4096 || b[0x7b] != 26 || b[0x7d] != 18 {
					t.Fatal("unexpected fixture")
				}
				b[tc.off] = w
				tbl := openAttachment(t, attachmentPath(t, b, nil, ""))
				_, err := tbl.Read(0)
				if err == nil || errors.Is(err, gopxlib.ErrUnsupported) || !strings.Contains(err.Error(), tc.name) || !strings.Contains(err.Error(), "record 0") {
					t.Fatalf("Read(0) = %v, want a width error for %s", err, tc.name)
				}
			})
		}
	}
}

func TestBlobUnsupportedTypesStayUnsupported(t *testing.T) {
	for _, code := range []byte{0x0e, 0x0f, 0x10} {
		b := readFile(t, "testdata/attachments.db")
		if len(b) != 4096 || b[0x7a] != 0x0c {
			t.Fatal("unexpected fixture")
		}
		b[0x7a] = code
		tbl := openAttachment(t, attachmentPath(t, b, nil, ""))
		if _, err := tbl.Read(0); !errors.Is(err, gopxlib.ErrUnsupported) {
			t.Errorf("type %#x: %v", code, err)
		}
	}
}

func TestBlobRejectsBadBlockLayout(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  int
		edit func([]byte, []byte)
	}{
		{"wrong_header_type", 3, func(r, b []byte) { b[0] = 4 }},
		{"wrong_unit_size", 3, func(r, b []byte) { b[16] = 8 }},
		{"wrong_base_size", 4, func(r, b []byte) { b[12] = 8 }},
		{"type3_block_count", 3, func(r, b []byte) { b[4097] = 2 }},
		{"misaligned_block", 3, func(r, b []byte) {
			// Move the entire group and update its two references. Bytes and slots
			// still match, but the group no longer starts on a 4 KiB boundary.
			copy(b[4352:8448], b[4096:8192])
			for _, at := range []int{20, 38} {
				binary.LittleEndian.PutUint32(r[at:], binary.LittleEndian.Uint32(r[at:])+256)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mb := readFile(t, "testdata/attachments.db"), readFile(t, "testdata/attachments.mb")
			if len(db) != 4096 || len(mb) != 16384 || db[0] != 50 || mb[4096] != 3 || mb[8192] != 2 {
				t.Fatal("unexpected fixture")
			}
			start := 2048 + 6 + tc.row*50
			tc.edit(db[start:start+50], mb)
			tbl := openAttachment(t, attachmentPath(t, db, mb, ".mb"))
			checkAttachment(t, getRow(t, tbl, 0), 0)
			if _, err := tbl.Read(tc.row); err == nil {
				t.Fatalf("Read(%d) accepted %s", tc.row, tc.name)
			}
			checkAttachment(t, getRow(t, tbl, 6), 6)
		})
	}
}

func TestBlobRelativePathsBoundAtOpen(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		name := "auto"
		if explicit {
			name = "explicit"
		}
		t.Run(name, func(t *testing.T) {
			db, mb := readFile(t, "testdata/attachments.db"), readFile(t, "testdata/attachments.mb")
			if len(mb) != 16384 || mb[8192] != 2 {
				t.Fatal("unexpected fixture")
			}
			path := attachmentPath(t, db, mb, ".mb")
			// Same layout but a visibly different type 2 payload in another directory.
			mb[8192+9+3000] ^= 0xff
			other := attachmentPath(t, db, mb, ".mb")
			t.Chdir(filepath.Dir(path))
			var opts []gopxlib.Option
			if explicit {
				opts = append(opts, gopxlib.WithBlobFile("Снимок.2026.mb"))
			}
			tbl := openAttachment(t, filepath.Base(path), opts...)
			t.Chdir(filepath.Dir(other))
			data, ok := getRow(t, tbl, 4).Get("DATA")
			b, isBytes := data.([]byte)
			if !ok || !isBytes || !bytes.Equal(b, largeAttachment()) {
				t.Error("the lazy read used a different table's MB after the working directory changed")
			}
		})
	}
}

func TestBlobDirectoryIsNotTruncatedData(t *testing.T) {
	tbl := openAttachment(t, "testdata/attachments.db", gopxlib.WithBlobFile(t.TempDir()))
	_, err := tbl.Read(4)
	if err == nil || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("directory error = %v", err)
	}
}

func TestBlobAutomaticPathWithoutExtension(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plain")
	for _, suffix := range []string{"db", "mb"} {
		target := path
		if suffix == "mb" {
			target += ".mb"
		}
		if err := os.WriteFile(target, readFile(t, "testdata/attachments."+suffix), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tbl := openAttachment(t, path)
	checkAttachment(t, getRow(t, tbl, 4), 4)
}
