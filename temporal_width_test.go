package gopxlib_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// A damaged width is detected by the C bridge, before newRow decodes values.
// A diagnostic should refer to the same field name that Fields exposes.
func TestTemporalWidthErrorUsesDecodedName(t *testing.T) {
	for _, tc := range []struct {
		pos            int
		old, raw, name string
		width          byte
	}{
		{0, "DAY", "\xc4\xcd\xc8", "ДНИ", 4},
		{1, "CLOCK", "\xc2\xd0\xc5\xcc\xdf", "ВРЕМЯ", 4},
		{2, "STAMP", "\xcc\xc5\xd2\xca\xc0", "МЕТКА", 8},
	} {
		t.Run(tc.old, func(t *testing.T) {
			b := readFile(t, "testdata/temporal.db")
			p := bytes.Index(b, []byte(tc.old+"\x00"))
			size := 0x79 + 2*tc.pos
			if len(b) != 4096 || p < 0 || p >= 2048 || b[size] != tc.width || len(tc.old) != len(tc.raw) {
				t.Fatal("unexpected temporal.db schema")
			}
			copy(b[p:], tc.raw)
			b[size]--
			tbl, err := gopxlib.Open(writeCopy(t, b), gopxlib.WithFieldNameEncoding("windows-1251"))
			if err != nil {
				t.Fatal(err)
			}
			defer tbl.Close()
			fields, err := tbl.Fields()
			if err != nil || len(fields) != 4 || fields[tc.pos].Name != tc.name || fields[tc.pos].Size != int(tc.width-1) {
				t.Fatalf("Fields = (%v, %v), want %s with shortened width", fields, err, tc.name)
			}
			check := func(record int, err error) {
				t.Helper()
				if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("record %d", record)) ||
					!strings.Contains(err.Error(), tc.name) || !strings.Contains(err.Error(), fields[tc.pos].Kind.String()) {
					t.Errorf("error = %v, want record %d, %s and its kind", err, record, tc.name)
				}
			}
			_, err = tbl.Read(1)
			check(1, err)
			n := 0
			for _, err := range tbl.Rows() {
				check(0, err)
				n++
			}
			if n != 1 {
				t.Fatalf("Rows yielded %d times, want one error", n)
			}
		})
	}
}
