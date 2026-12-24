//go:build unix

package gopxlib_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// A path with a symlink followed by .. must select the same directory
// for the DB and its MB. filepath.Join would erase the component under test.
func TestBlobPathsWithSymlinkParent(t *testing.T) {
	db := readFile(t, "testdata/attachments.db")
	mb := readFile(t, "testdata/attachments.mb")
	if len(mb) != 16384 || mb[8192] != 2 {
		t.Fatal("unexpected MB fixture layout")
	}
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	child := filepath.Join(realDir, "child")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(child, filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "sample.db"), db, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "sample.mb"), mb, 0600); err != nil {
		t.Fatal(err)
	}
	// A different, well-formed MB under the lexically cleaned path.
	mb[8192+9+3000] ^= 0xff
	if err := os.WriteFile(filepath.Join(dir, "sample.mb"), mb, 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, tc := range []struct{ name, base, explicit string }{
		{"auto_relative", "alias/../sample.db", ""},
		{"auto_absolute", dir + "/alias/../sample.db", ""},
		{"explicit_relative", "real/sample.db", "alias/../sample.mb"},
		{"explicit_absolute", "real/sample.db", dir + "/alias/../sample.mb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tbl := openAttachment(t, tc.base, gopxlib.WithBlobFile(tc.explicit))
			t.Chdir(t.TempDir())
			checkAttachment(t, getRow(t, tbl, 4), 4)
		})
	}
}

func TestBlobMissingIntermediateDirectory(t *testing.T) {
	path := attachmentPath(t, readFile(t, "testdata/attachments.db"), readFile(t, "testdata/attachments.mb"), ".mb")
	dir := filepath.Dir(path)
	explicit := dir + "/missing/../Снимок.2026.mb"
	if _, err := os.Stat(explicit); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected a missing path, got %v", err)
	}
	tbl := openAttachment(t, path, gopxlib.WithBlobFile(explicit))
	checkAttachment(t, getRow(t, tbl, 0), 0)
	if _, err := tbl.Read(4); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("external read = %v, want fs.ErrNotExist", err)
	}
}
