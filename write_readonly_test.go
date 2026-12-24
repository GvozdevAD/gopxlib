//go:build !windows

package gopxlib_test

import (
	"io/fs"
	"os"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

func TestWithWriteRejectsReadonlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permissions")
	}
	p := writeCopy(t, readFile(t, "testdata/people.db")) // 0400
	_, err := gopxlib.Open(p, gopxlib.WithWrite())
	expectErr(t, "open with WithWrite", err, fs.ErrPermission)

	tbl, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("open read-only: %v", err)
	}
	defer tbl.Close()
	if count, err := tbl.Count(); err != nil || count != 3 {
		t.Fatalf("read-only count: got %d, %v; want 3", count, err)
	}
}
