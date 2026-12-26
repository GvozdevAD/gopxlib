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
		// updWant is the sentinel Update must report; zero means
		// ErrInvalidValue. A BCD change set is rejected by the BCD table
		// gate before the value is validated.
		updWant error
	}{
		{"numbers.db", "S", "short_null_code", int16(math.MinInt16), nil},
		{"numbers.db", "L", "long_null_code", int32(math.MinInt32), nil},
		{"numbers.db", "A", "autoinc_null_code", int32(math.MinInt32), nil},
		{"people.db", "NAME", "empty_alpha", "", nil},
		{"people.db", "NAME", "interior_nul", "A\x00B", nil},
		{"people.db", "NAME", "leading_nul", "\x00B", nil},
		{"temporal.db", "DAY", "shifted_midnight", shifted, nil},
		{"temporal.db", "STAMP", "non_utc_stamp", shifted, nil},
		{"amounts.db", "EXACT", "trailing_point", "7.", s10Boundary},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tbl, path := openWriteCopy(t, tc.file)
			before := readFile(t, filepath.Join("testdata", tc.file))
			fields, err := tbl.Fields()
			if err != nil {
				t.Fatal(err)
			}
			values := fillRow(t, fields)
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
			updWant := tc.updWant
			if updWant == nil {
				updWant = gopxlib.ErrInvalidValue
			}
			upd := tbl.Update(0, map[string]any{tc.field: tc.value})
			for op, e := range map[string]error{"insert": ins, "update": upd} {
				want := updWant
				if op == "insert" {
					want = gopxlib.ErrInvalidValue
				}
				if !errors.Is(e, want) || !strings.Contains(e.Error(), tc.field) {
					t.Errorf("%s %s: got %v, want an error wrapping %v that names the field", op, tc.field, e, want)
				}
			}
			if err := tbl.Close(); err != nil {
				t.Fatal(err)
			}
			assertUnchanged(t, path, before)
		})
	}
}

// fillRow returns a value for every field that passes validation, so a
// test can override exactly one field and observe its own error. BCD
// fields get a correctly scaled zero: BCD writes are rejected in this
// release, but a malformed value must still be reported first.
func fillRow(t *testing.T, fields []gopxlib.Field) []any {
	t.Helper()
	row := make([]any, len(fields))
	for i, f := range fields {
		switch f.Kind {
		case gopxlib.KindAlpha:
			row[i] = strings.Repeat("x", f.Size)
		case gopxlib.KindBytes:
			row[i] = make([]byte, f.Size)
		case gopxlib.KindShort:
			row[i] = int16(0)
		case gopxlib.KindLong, gopxlib.KindAutoInc:
			row[i] = int32(0)
		case gopxlib.KindLogical:
			row[i] = false
		case gopxlib.KindNumber, gopxlib.KindCurrency:
			row[i] = float64(0)
		case gopxlib.KindBCD:
			s := "0"
			if f.Scale > 0 {
				s = "0." + strings.Repeat("0", f.Scale)
			}
			row[i] = s
		case gopxlib.KindDate:
			row[i] = time.Date(2000, 2, 29, 0, 0, 0, 0, time.UTC)
		case gopxlib.KindTime:
			row[i] = 12 * time.Hour
		case gopxlib.KindTimestamp:
			row[i] = time.Date(2000, 2, 29, 12, 0, 0, 0, time.UTC)
		default:
			t.Fatalf("field %d: unsupported kind %#x", i, f.Kind)
		}
	}
	return row
}

func TestWriteAdjacentValuesPassValidation(t *testing.T) {
	tbl, p := openWriteCopy(t, "numbers.db")
	n, err := tbl.Insert(int16(-32767), int32(-2147483647), int32(-2147483647), false, 0.0)
	if err != nil {
		t.Fatalf("insert lower bounds: %v", err)
	}
	got, err := tbl.Read(n)
	if err != nil {
		t.Fatalf("read lower bounds: %v", err)
	}
	s, _ := got.Get("S")
	l, _ := got.Get("L")
	a, _ := got.Get("A")
	f, _ := got.Get("F")
	num, _ := got.Get("N")
	if s != int16(-32767) || l != int32(-2147483647) || a != int32(-2147483647) || f != false || num != 0.0 {
		t.Fatalf("record %d: got (%v, %v, %v, %v, %v), want (-32767, -2147483647, -2147483647, false, 0.0)", n, s, l, a, f, num)
	}
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	if count, err := func() (int, error) {
		ro, err := gopxlib.Open(p)
		if err != nil {
			return 0, err
		}
		defer ro.Close()
		return ro.Count()
	}(); err != nil || count != 6 {
		t.Fatalf("reopened count: got %d, %v; want 6", count, err)
	}
	alpha, _ := openWriteCopy(t, "people.db")
	n, err = alpha.Insert(int32(0), " ")
	if err != nil {
		t.Fatalf("insert one space: %v", err)
	}
	got, err = alpha.Read(n)
	if err != nil {
		t.Fatalf("read one space: %v", err)
	}
	name, _ := got.Get("NAME")
	if name != " " {
		t.Fatalf("record %d: got %q, want a single space", n, name)
	}
}

func TestWriteFullFractionScale(t *testing.T) {
	// BCD writes are unsupported in this release (pxlib 0.6.10 corrupts
	// the scale), so even a correctly formatted scale-32 value is rejected
	// before the file is touched.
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
	// Both updates are rejected by the BCD table gate before the value is
	// validated: an update rewrites every field of the record, so a BCD
	// field cannot round-trip even when the change set does not name it.
	expectErr(t, "32 fractional digits", tbl.Update(0, map[string]any{"EXACT": "0." + frac}), s10Boundary)
	expectErr(t, "33 significant digits", tbl.Update(0, map[string]any{"EXACT": "1." + frac}), s10Boundary)
	// Insert on the same table is rejected by the BCD gate as well.
	_, insErr := tbl.Insert(int32(1), 0.25, []byte{1, 2, 3, 4, 5}, "0."+frac, "0", []byte{0, 7})
	expectErr(t, "insert BCD", insErr, s10Boundary)
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	assertUnchanged(t, p, data)
}
