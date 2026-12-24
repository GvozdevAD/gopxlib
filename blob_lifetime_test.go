package gopxlib

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// Reproduce the interval between ReadRecord and newRow without scheduling
// assumptions. The two calls are the same steps taken by Table.Read.
func TestBlobPendingSnapshotCannotReopenClosedFile(t *testing.T) {
	for _, mode := range []string{"unopened", "already_open"} {
		t.Run(mode, func(t *testing.T) {
			tbl, err := Open("testdata/attachments.db")
			if err != nil {
				t.Fatal(err)
			}
			defer tbl.Close()
			if mode == "already_open" {
				if _, err := tbl.Read(4); err != nil {
					t.Fatal(err)
				}
			}
			values, err := tbl.t.ReadRecord(4)
			if err != nil {
				t.Fatal(err)
			}
			opened := tbl.blob.f
			if (opened != nil) != (mode == "already_open") {
				t.Fatal("unexpected MB file state before Close")
			}
			alias := *tbl
			if err := alias.Close(); err != nil {
				t.Fatal(err)
			}
			if opened != nil {
				if _, err := opened.Stat(); !errors.Is(err, fs.ErrClosed) {
					t.Fatalf("previous MB handle after Close: %v", err)
				}
			}
			_, err = tbl.newRow(4, values)
			if !errors.Is(err, ErrClosed) {
				t.Errorf("pending external read after Close = %v, want ErrClosed", err)
			}
			if tbl.blob.f != nil {
				t.Error("closing a table left an MB open after a pending read resumed")
			}
		})
	}
}

func TestBlobFallbackOnlyOnMissingFile(t *testing.T) {
	// An embedded NUL is a portable way of forcing a non-ENOENT open error
	// in the candidate selection helper without relying on process privileges.
	const bad = "bad\x00name.mb"
	_, want := os.Open(bad)
	if want == nil || errors.Is(want, fs.ErrNotExist) {
		t.Fatalf("test setup: %v", want)
	}
	missing := filepath.Join(t.TempDir(), "absent.mb")
	for _, candidates := range [][]string{{bad, "testdata/attachments.mb"}, {missing, bad}} {
		s := blobStore{auto: candidates}
		s.mu.Lock()
		_, err := s.open()
		s.mu.Unlock()
		s.close()
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("open(%q) = %v, want original non-ENOENT error", candidates, err)
		}
	}
}

func TestBlobReadPreservesIOError(t *testing.T) {
	f, err := os.Open("testdata/attachments.mb")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := readMB(f, make([]byte, 1), 0); !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("read from closed file = %v, want fs.ErrClosed", err)
	}
}
