package gopxlib_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	gopxlib "github.com/GvozdevAD/gopxlib"
)

func openFixture(t *testing.T, name string) *gopxlib.Table {
	t.Helper()
	tbl, err := gopxlib.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	t.Cleanup(func() {
		if err := tbl.Close(); err != nil {
			t.Errorf("close %s: %v", name, err)
		}
	})
	return tbl
}

func TestCloseKeepsOtherTableReadable(t *testing.T) {
	a := openFixture(t, "empty.db")
	b := openFixture(t, "people.db")
	if err := a.Close(); err != nil {
		t.Fatalf("close empty.db: %v", err)
	}
	got, err := b.Count()
	if err != nil {
		t.Fatalf("count people.db after closing empty.db: %v", err)
	}
	if got != 3 {
		t.Fatalf("people.db: got %d records, want 3", got)
	}
}

func TestDoubleCloseIsSafe(t *testing.T) {
	tbl := openFixture(t, "people.db")
	if err := tbl.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := tbl.Close(); err != nil {
		t.Fatalf("second close: got %v, want nil", err)
	}
}

func TestCountAfterCloseReturnsErrClosed(t *testing.T) {
	tbl := openFixture(t, "people.db")
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := tbl.Count(); !errors.Is(err, gopxlib.ErrClosed) {
		t.Fatalf("count after close: got %v, want ErrClosed", err)
	}
}

func TestCloseViaCopiedTableIsSafe(t *testing.T) {
	a := openFixture(t, "people.db")
	b := *a // shares the same native state
	if err := b.Close(); err != nil {
		t.Fatalf("close the copy: %v", err)
	}
	if _, err := a.Count(); !errors.Is(err, gopxlib.ErrClosed) {
		t.Fatalf("count through the original after the copy closed: got %v, want ErrClosed", err)
	}
}

func TestOpenRejectsNULInPath(t *testing.T) {
	_, err := gopxlib.Open("testdata/people.db\x00.bak")
	if !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("NUL in path: got %v, want fs.ErrInvalid", err)
	}
}

func TestOpenDistinguishesMissingFile(t *testing.T) {
	_, err := gopxlib.Open(filepath.Join(t.TempDir(), "absent.db"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("absent.db: got %v, want fs.ErrNotExist", err)
	}
}

func TestOpenRejectsTruncatedHeader(t *testing.T) {
	p := writeCopy(t, readFile(t, "testdata/people.db")[:8])
	_, err := gopxlib.Open(p)
	if !errors.Is(err, gopxlib.ErrOpen) {
		t.Fatalf("8-byte header: got %v, want ErrOpen", err)
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("8-byte header: error %v must not be confused with path errors", err)
	}
}

func TestOpenReadOnlyFileLeavesItUnchanged(t *testing.T) {
	original := readFile(t, "testdata/people.db")
	p := writeCopy(t, original)
	tbl, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("open %s: %v", p, err)
	}
	if _, err := tbl.Count(); err != nil {
		t.Fatalf("count %s: %v", p, err)
	}
	if err := tbl.Close(); err != nil {
		t.Fatalf("close %s: %v", p, err)
	}
	if !bytes.Equal(readFile(t, p), original) {
		t.Fatalf("reading %s changed its contents", p)
	}
}

func TestOpenTableWithoutRecords(t *testing.T) {
	tbl := openFixture(t, "empty.db")
	got, err := tbl.Count()
	if err != nil {
		t.Fatalf("count empty.db: %v", err)
	}
	if got != 0 {
		t.Fatalf("empty.db: got %d records, want 0", got)
	}
}

func TestOpenRecoversAfterFailedOpens(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent.db")
	truncated := writeCopy(t, readFile(t, "testdata/people.db")[:8])
	for i := range 3 {
		if _, err := gopxlib.Open(missing); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("attempt %d on absent.db: got %v, want fs.ErrNotExist", i, err)
		}
		if _, err := gopxlib.Open(truncated); !errors.Is(err, gopxlib.ErrOpen) {
			t.Fatalf("attempt %d on truncated header: got %v, want ErrOpen", i, err)
		}
	}
	tbl := openFixture(t, "people.db")
	got, err := tbl.Count()
	if err != nil {
		t.Fatalf("count people.db after failed opens: %v", err)
	}
	if got != 3 {
		t.Fatalf("people.db after failed opens: got %d records, want 3", got)
	}
}

func TestConcurrentCloseAndCount(t *testing.T) {
	tbl := openFixture(t, "people.db")
	errCh := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Go(func() {
		errCh <- tbl.Close()
	})
	for range 100 {
		_, _ = tbl.Count()
	}
	wg.Wait()
	if err := <-errCh; err != nil {
		t.Fatalf("close in another goroutine: %v", err)
	}
}

func TestCloseReleasesFileDescriptors(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skipf("file descriptor accounting is not available on %s", runtime.GOOS)
	}
	base, err := fdCount()
	if err != nil {
		t.Skipf("read /dev/fd: %v", err)
	}
	const n = 5
	tbls := make([]*gopxlib.Table, n)
	for i := range tbls {
		tbls[i], err = gopxlib.Open("testdata/people.db")
		if err != nil {
			t.Fatalf("open people.db #%d: %v", i, err)
		}
	}
	t.Cleanup(func() {
		for _, tbl := range tbls {
			_ = tbl.Close()
		}
	})
	mid, err := fdCount()
	if err != nil {
		t.Fatal(err)
	}
	if mid < base+n {
		t.Fatalf("with %d tables open: %d descriptors, want at least %d", n, mid, base+n)
	}
	for _, tbl := range tbls {
		if err := tbl.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
	}
	after, err := fdCount()
	if err != nil {
		t.Fatal(err)
	}
	if after > base+1 {
		t.Fatalf("after closing all tables: %d descriptors, want at most %d", after, base+1)
	}
}

func fdCount() (int, error) {
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		return 0, err
	}
	return len(entries), nil
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeCopy(t *testing.T, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "Моя таблица.DB")
	if err := os.WriteFile(p, b, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(p, 0o600); err != nil {
			t.Error(err)
		}
	})
	return p
}
