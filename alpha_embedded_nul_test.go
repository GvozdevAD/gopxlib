package gopxlib_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// patchPeopleEmbeddedNUL returns people.db with the NAME field of the
// first record (16-byte Alpha) rewritten to "A\0" + afterNUL + NUL
// padding: a NUL byte embedded in the middle of the value by a
// "foreign writer".
func patchPeopleEmbeddedNUL(t *testing.T, afterNUL byte) []byte {
	t.Helper()
	data := readFile(t, "testdata/people.db")
	i := bytes.Index(data, []byte("Ada\x00"))
	if i < 0 {
		t.Fatal("people.db fixture changed: record 0 NAME no longer starts with Ada")
	}
	data[i] = 'A'
	data[i+1] = 0
	data[i+2] = afterNUL
	return data
}

func embeddedNULAlphaTable(t *testing.T, afterNUL byte) (*gopxlib.Table, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "embedded.db")
	if err := os.WriteFile(p, patchPeopleEmbeddedNUL(t, afterNUL), 0o600); err != nil {
		t.Fatal(err)
	}
	tbl, err := gopxlib.Open(p)
	if err != nil {
		t.Fatalf("open embedded-NUL table: %v", err)
	}
	return tbl, p
}

// A NUL byte before the end of an Alpha field is padding only when
// nothing but NUL follows it. Any other byte after the first NUL means a
// foreign writer embedded a NUL inside the value; Read must report the
// field with a distinguishable error instead of silently returning the
// prefix.
func TestReadAlphaEmbeddedNULIsError(t *testing.T) {
	for _, tc := range []struct {
		name     string
		afterNUL byte
	}{
		{"data after NUL", 'B'},
		{"space after NUL", ' '},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tbl, p := embeddedNULAlphaTable(t, tc.afterNUL)
			defer tbl.Close()
			_, err := tbl.Read(0)
			if !errors.Is(err, gopxlib.ErrAlphaNUL) {
				t.Fatalf("read record 0: got %v, want an error satisfying ErrAlphaNUL", err)
			}
			if !strings.Contains(err.Error(), `field "NAME"`) {
				t.Fatalf("read record 0: error misses the field name: %v", err)
			}
			// The failure is per record: the other rows keep reading.
			for pos, wantID := range []int32{87, 50} {
				row, err := tbl.Read(pos + 1)
				if err != nil {
					t.Fatalf("read record %d: %v", pos+1, err)
				}
				if id, _ := row.Get("ID"); id != wantID {
					t.Fatalf("record %d ID: got %v, want %d", pos+1, id, wantID)
				}
			}
			// The read does not modify the file.
			got, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, patchPeopleEmbeddedNUL(t, tc.afterNUL)) {
				t.Fatal("table file changed by a read")
			}
		})
	}
}
