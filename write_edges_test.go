package gopxlib_test

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GvozdevAD/gopxlib"
)

// Patch only copies of the Paradox 7 fixtures. Field descriptors start at 0x78.
// Each invalid layout must be rejected before accepting any write request.
func TestWriteRejectsUnverifiedLayout(t *testing.T) {
	for _, tc := range []struct {
		name, file    string
		offset        int
		before, after byte
	}{
		{"indexed_db", "people.db", 4, 2, 0},
		{"primary_key", "people.db", 35, 0, 1},
		{"write_protected", "people.db", 56, 0, 1},
		{"short_long", "people.db", 0x79, 4, 3},
		{"long_without_width_change", "people.db", 0x7a, 1, 4},
		{"record_size", "people.db", 0, 20, 21},
		{"bad_scale", "amounts.db", 0x7f, 4, 33},
		{"unknown", "people.db", 0x7a, 1, 0x30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := readFile(t, filepath.Join("testdata", tc.file))
			if len(data) < 144 || data[57] != 12 || data[tc.offset] != tc.before {
				t.Fatal("unexpected Paradox 7 fixture layout")
			}
			data[tc.offset] = tc.after
			path := filepath.Join(t.TempDir(), tc.file)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			ro, err := gopxlib.Open(path)
			if err != nil {
				t.Fatalf("ordinary open: %v", err)
			}
			if err := ro.Close(); err != nil {
				t.Fatal(err)
			}
			assertUnchanged(t, path, data)
			rw, err := gopxlib.Open(path, gopxlib.WithWrite())
			if rw != nil {
				if e := rw.Close(); e != nil {
					t.Fatal(e)
				}
				t.Error("WithWrite accepted an unverified layout")
			}
			assertUnchanged(t, path, data)
			expectErr(t, "WithWrite", err, gopxlib.ErrUnsupported)
		})
	}
}

func TestWriteClosedReadOnlyCopy(t *testing.T) {
	original := openFixture(t, "people.db")
	cp := *original
	if err := original.Close(); err != nil {
		t.Fatal(err)
	}
	n, err := cp.Insert(int32(1), "Ada")
	if n != -1 {
		t.Errorf("insert id = %d, want -1", n)
	}
	for op, got := range map[string]error{
		"insert": err,
		"update": cp.Update(0, map[string]any{"ID": int32(1)}),
		"delete": cp.Delete(0),
	} {
		if !errors.Is(got, gopxlib.ErrClosed) || errors.Is(got, gopxlib.ErrReadOnly) {
			t.Errorf("%s after Close = %v, want ErrClosed", op, got)
		}
	}
}

func TestWriteRejectsLossyInput(t *testing.T) {
	loc := time.FixedZone("UTC+3", 3*3600)
	shifted := time.Date(2024, 3, 5, 3, 0, 0, 0, loc)
	for _, tc := range []struct {
		file, field, name string
		value             any
	}{
		{"numbers.db", "S", "short_null_code", int16(math.MinInt16)},
		{"numbers.db", "L", "long_null_code", int32(math.MinInt32)},
		{"numbers.db", "A", "autoinc_null_code", int32(math.MinInt32)},
		{"people.db", "NAME", "empty_alpha", ""},
		{"people.db", "NAME", "interior_nul", "A\x00B"},
		{"people.db", "NAME", "leading_nul", "\x00B"},
		{"temporal.db", "DAY", "shifted_midnight", shifted},
		{"temporal.db", "STAMP", "non_utc_stamp", shifted},
		{"amounts.db", "WHOLE", "trailing_point", "7."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tbl, path := openWriteCopy(t, tc.file)
			before := readFile(t, filepath.Join("testdata", tc.file))
			fields, err := tbl.Fields()
			if err != nil {
				t.Fatal(err)
			}
			values := make([]any, len(fields))
			found := false
			for i, f := range fields {
				if f.Name == tc.field {
					values[i] = tc.value
					found = true
				}
			}
			if !found {
				t.Fatalf("missing fixture column %s", tc.field)
			}
			n, ins := tbl.Insert(values...)
			if n != -1 {
				t.Errorf("insert id = %d, want -1", n)
			}
			upd := tbl.Update(0, map[string]any{tc.field: tc.value})
			for op, e := range map[string]error{"insert": ins, "update": upd} {
				if !errors.Is(e, gopxlib.ErrInvalidValue) || !strings.Contains(e.Error(), tc.field) {
					t.Errorf("%s %s: got %v, want ErrInvalidValue for that field", op, tc.field, e)
				}
			}
			if err := tbl.Close(); err != nil {
				t.Fatal(err)
			}
			assertUnchanged(t, path, before)
		})
	}
}

func TestWriteAdjacentValuesPassValidation(t *testing.T) {
	tbl, p := openWriteCopy(t, "numbers.db")
	n, err := tbl.Insert(int16(-32767), int32(-2147483647), int32(-2147483647), false, 0.0)
	if n != -1 {
		t.Fatalf("insert id = %d, want -1", n)
	}
	expectErr(t, "lower bounds", err, s10Boundary)
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	assertUnchanged(t, p, readFile(t, "testdata/numbers.db"))
	alpha, path := openWriteCopy(t, "people.db")
	_, err = alpha.Insert(int32(0), " ")
	expectErr(t, "one space", err, s10Boundary)
	if err := alpha.Close(); err != nil {
		t.Fatal(err)
	}
	assertUnchanged(t, path, readFile(t, "testdata/people.db"))
}

func TestWriteFullFractionScale(t *testing.T) {
	data := readFile(t, "testdata/amounts.db")
	if len(data) < 144 || data[57] != 12 || data[0x7f] != 4 {
		t.Fatal("unexpected amounts layout")
	}
	data[0x7f] = 32
	p := filepath.Join(t.TempDir(), "scale32.db")
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	tbl, err := gopxlib.Open(p, gopxlib.WithWrite())
	if err != nil {
		t.Fatal(err)
	}
	defer tbl.Close()
	frac := strings.Repeat("1", 32)
	expectErr(t, "32 fractional digits", tbl.Update(0, map[string]any{"EXACT": "0." + frac}), s10Boundary)
	expectErr(t, "33 significant digits", tbl.Update(0, map[string]any{"EXACT": "1." + frac}), gopxlib.ErrInvalidValue)
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	assertUnchanged(t, p, data)
}
