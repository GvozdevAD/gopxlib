package gopxlib_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

func TestBlobExplicitFileOverridesAutomaticPath(t *testing.T) {
	db, mb := readFile(t, "testdata/attachments.db"), readFile(t, "testdata/attachments.mb")
	// The automatic candidate exists but cannot supply any external value.
	path := attachmentPath(t, db, mb[:4096], ".mb")
	other := filepath.Join(t.TempDir(), "Связанные данные.MB")
	if err := os.WriteFile(other, mb, 0600); err != nil {
		t.Fatal(err)
	}
	tbl := openAttachment(t, path, gopxlib.WithBlobFile(other))
	checkAttachment(t, getRow(t, tbl, 3), 3)
	checkAttachment(t, getRow(t, tbl, 4), 4)
}

func TestBlobExplicitMissingFileDoesNotFallBack(t *testing.T) {
	db, mb := readFile(t, "testdata/attachments.db"), readFile(t, "testdata/attachments.mb")
	path := attachmentPath(t, db, mb, ".mb")
	missing := filepath.Join(t.TempDir(), "absent.mb")
	tbl := openAttachment(t, path, gopxlib.WithBlobFile(missing))
	checkAttachment(t, getRow(t, tbl, 0), 0)
	if _, err := tbl.Read(4); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Read(4) = %v, want missing explicit MB", err)
	}
	if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("explicit MB was created: %v", err)
	}
	auto := openAttachment(t, path, gopxlib.WithBlobFile(""))
	checkAttachment(t, getRow(t, auto, 4), 4)
}

func TestBlobExplicitPathRejectsNUL(t *testing.T) {
	tbl, err := gopxlib.Open("testdata/attachments.db", gopxlib.WithBlobFile("file.mb\x00suffix"))
	if tbl != nil {
		_ = tbl.Close()
	}
	if tbl != nil || !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("Open = (%v, %v), want nil and fs.ErrInvalid", tbl, err)
	}
}
