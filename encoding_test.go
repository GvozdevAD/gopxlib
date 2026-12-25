package gopxlib_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/GvozdevAD/gopxlib"
)

// The fixtures in testdata were generated for review and regenerate
// byte-for-byte via testdata/generate_cases.go. In every table record 0 has
// ID = int32(13) and record 1 keeps the original "Boris" row.

// openFixture opens one encoding fixture and registers its cleanup.
func openEncodingFixture(t testing.TB, file string, opts ...gopxlib.Option) *gopxlib.Table {
	t.Helper()
	path := filepath.Join("testdata", file)
	tbl, err := gopxlib.Open(path, opts...)
	if err != nil {
		t.Fatalf("open %s: %v", file, err)
	}
	t.Cleanup(func() {
		if err := tbl.Close(); err != nil {
			t.Errorf("close %s: %v", file, err)
		}
	})
	return tbl
}

// nameOf reads NAME from record 0, failing on any error.
func nameOf(t *testing.T, tbl *gopxlib.Table, field string) any {
	t.Helper()
	row, err := tbl.Read(0)
	if err != nil {
		t.Fatalf("read record 0: %v", err)
	}
	got, ok := row.Get(field)
	if !ok {
		t.Fatalf("row misses field %q", field)
	}
	return got
}

// idOf0 reads ID from record 0, failing on any error.
func idOf0(t *testing.T, tbl *gopxlib.Table) any {
	t.Helper()
	row, err := tbl.Read(0)
	if err != nil {
		t.Fatalf("read record 0: %v", err)
	}
	id, ok := row.Get("ID")
	if !ok {
		t.Fatal("row misses field ID")
	}
	return id
}

// TestCP866DecodesCyrillicValue reads the CP866 sample with the code page
// from the header and expects the exact Cyrillic string, not raw bytes.
func TestCP866DecodesCyrillicValue(t *testing.T) {
	tbl := openEncodingFixture(t, "cp866.db")
	if got := nameOf(t, tbl, "NAME"); got != "Привет" {
		t.Fatalf("NAME: got %q, want %q", got, "Привет")
	}
	if got := idOf0(t, tbl); got != int32(13) {
		t.Fatalf("ID: got %v, want %v", got, int32(13))
	}
	// The untouched second row keeps the original ASCII value.
	row, err := tbl.Read(1)
	if err != nil {
		t.Fatalf("read record 1: %v", err)
	}
	if got, ok := row.Get("NAME"); !ok || got != "Boris" {
		t.Fatalf("record 1 NAME: got %v (ok=%v), want Boris", got, ok)
	}
}

// TestCP1251DecodesCyrillicValue reads the Windows-1251 sample with the
// code page from the header and expects the exact Cyrillic string.
func TestCP1251DecodesCyrillicValue(t *testing.T) {
	tbl := openEncodingFixture(t, "cp1251.db")
	if got := nameOf(t, tbl, "NAME"); got != "Привет" {
		t.Fatalf("NAME: got %q, want %q", got, "Привет")
	}
	if got := idOf0(t, tbl); got != int32(13) {
		t.Fatalf("ID: got %v, want %v", got, int32(13))
	}
}

// TestCP850DecodesLatinExtended reads the CP850 sample (Caf\x82 \x9b) with
// the code page from the header and expects the accented characters.
func TestCP850DecodesLatinExtended(t *testing.T) {
	tbl := openEncodingFixture(t, "cp850.db")
	if got := nameOf(t, tbl, "NAME"); got != "Café ø" {
		t.Fatalf("NAME: got %q, want %q", got, "Café ø")
	}
}

// TestWindows1252DecodesLatinExtended reads the Windows-1252 sample
// (Caf\xe9 \xf8) with the code page from the header.
func TestWindows1252DecodesLatinExtended(t *testing.T) {
	tbl := openEncodingFixture(t, "cp1252.db")
	if got := nameOf(t, tbl, "NAME"); got != "Café ø" {
		t.Fatalf("NAME: got %q, want %q", got, "Café ø")
	}
}

// TestCP866AliasSpellings proves the encoding option accepts the common
// aliases, case-insensitively. Every alias must decode the same bytes.
func TestCP866AliasSpellings(t *testing.T) {
	for _, alias := range []string{"cp866", "CP866", "Cp866", "866", "CP 866", "cp_866", "IBM-CP866", "ibm866"} {
		tbl := openEncodingFixture(t, "cp866.db", gopxlib.WithEncoding(alias))
		if got := nameOf(t, tbl, "NAME"); got != "Привет" {
			t.Fatalf("alias %q: NAME got %q, want %q", alias, got, "Привет")
		}
	}
}

// TestUnknownEncodingNameIsRejected proves that an unsupported encoding
// name fails Open with ErrUnknownEncoding instead of guessing.
func TestUnknownEncodingNameIsRejected(t *testing.T) {
	path := filepath.Join("testdata", "cp866.db")
	for _, tc := range []struct {
		opts []gopxlib.Option
		want error // nil means Open must succeed
	}{
		{opts: []gopxlib.Option{gopxlib.WithEncoding("utf-8")}, want: gopxlib.ErrUnknownEncoding},
		{opts: []gopxlib.Option{gopxlib.WithFieldNameEncoding("iso-8859-1")}, want: gopxlib.ErrUnknownEncoding},
		{opts: []gopxlib.Option{gopxlib.WithEncoding("")}, want: nil}, // empty is "use the header"
	} {
		tbl, err := gopxlib.Open(path, tc.opts...)
		if tc.want == nil {
			if err != nil {
				t.Fatalf("open with empty name: got err %v, want nil", err)
			}
			tbl.Close()
			continue
		}
		if err == nil || !errors.Is(err, tc.want) {
			t.Fatalf("open %v: got err %v, want %v", tc.opts, err, tc.want)
		}
	}
}

// TestCyrillicFieldNameDecodes proves field names are decoded with the
// selected name code page and that Fields and Row.Get agree on the name.
func TestCyrillicFieldNameDecodes(t *testing.T) {
	tbl := openEncodingFixture(t, "mixed.db", gopxlib.WithFieldNameEncoding("windows-1251"))
	fields, err := tbl.Fields()
	if err != nil {
		t.Fatalf("fields: %v", err)
	}
	want := []string{"ID", "ТЕМА"}
	got := make([]string, len(fields))
	for i, f := range fields {
		got[i] = f.Name
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("field names: got %v, want %v", got, want)
	}
	if got := nameOf(t, tbl, "ТЕМА"); got != "Привет" {
		t.Fatalf("ТЕМА: got %v, want %q", got, "Привет")
	}
}

// TestMixedNameAndDataEncodings proves the name and the value are decoded
// with independent code pages: name from WithFieldNameEncoding, value from
// the header (CP866).
func TestMixedNameAndDataEncodings(t *testing.T) {
	tbl := openEncodingFixture(t, "mixed.db", gopxlib.WithFieldNameEncoding("windows-1251"))
	if got := nameOf(t, tbl, "ТЕМА"); got != "Привет" {
		t.Fatalf("value: got %q, want %q", got, "Привет")
	}
	// The same bytes decoded with the name's code page (Windows-1251) would
	// give a different string; the value must keep the header code page.
	tbl2 := openEncodingFixture(t, "mixed.db", gopxlib.WithEncoding("windows-1251"))
	if got := nameOf(t, tbl2, "ТЕМА"); got != "ЏаЁўҐв" {
		t.Fatalf("value with windows-1251: got %q, want %q", got, "ЏаЁўҐв")
	}
}

// TestExplicitEncodingOverridesHeader proves WithEncoding wins over the
// header code page: the header says 1252, the option says CP866, and the
// CP866 decoding must appear.
func TestExplicitEncodingOverridesHeader(t *testing.T) {
	tbl := openEncodingFixture(t, "override.db", gopxlib.WithEncoding("cp866"))
	if got := nameOf(t, tbl, "NAME"); got != "Привет" {
		t.Fatalf("NAME: got %q, want %q", got, "Привет")
	}
}

// TestUnmappedByteIsAnError proves a byte the header code page cannot map
// (0x8F in Windows-1252) is not silently replaced: Read must fail with
// ErrUndecodable instead of returning a string with U+FFFD.
func TestUnmappedByteIsAnError(t *testing.T) {
	tbl := openEncodingFixture(t, "override.db")
	_, err := tbl.Read(0)
	if err == nil || !errors.Is(err, gopxlib.ErrUndecodable) {
		t.Fatalf("read: got err %v, want ErrUndecodable", err)
	}
}

// TestUnknownCodePageFallsBackToASCII proves a zero code page in the
// header keeps the table openable, but a non-ASCII byte in a value fails
// with ErrUndecodable rather than decoding as the wrong code page.
func TestUnknownCodePageFallsBackToASCII(t *testing.T) {
	tbl := openEncodingFixture(t, "unknown.db")
	if _, err := tbl.Fields(); err != nil {
		t.Fatalf("fields: %v", err)
	}
	_, err := tbl.Read(0)
	if err == nil || !errors.Is(err, gopxlib.ErrUndecodable) {
		t.Fatalf("read: got err %v, want ErrUndecodable", err)
	}
	// With an explicit option the same bytes decode correctly.
	tbl2 := openEncodingFixture(t, "unknown.db", gopxlib.WithEncoding("windows-1251"))
	if got := nameOf(t, tbl2, "NAME"); got != "Привет" {
		t.Fatalf("NAME: got %q, want %q", got, "Привет")
	}
}

// TestSpacesArePreserved proves leading and trailing spaces survive
// decoding untouched.
func TestSpacesArePreserved(t *testing.T) {
	tbl := openEncodingFixture(t, "spaces.db")
	if got := nameOf(t, tbl, "NAME"); got != "  Ada  " {
		t.Fatalf("NAME: got %q, want %q", got, "  Ada  ")
	}
}

// TestNullValueIsUnaffectedByEncoding proves NULL stays NULL and zero
// stays a value when encoding options are set: a decoder applied to NULL
// would corrupt it.
func TestNullValueIsUnaffectedByEncoding(t *testing.T) {
	tbl, err := gopxlib.Open(
		filepath.Join("testdata", "nulls.db"),
		gopxlib.WithEncoding("cp866"), gopxlib.WithFieldNameEncoding("windows-1251"),
	)
	if err != nil {
		t.Fatalf("open nulls.db with encodings: %v", err)
	}
	defer tbl.Close()
	// Record 1 of nulls.db: ID = 0 (a real value), NAME = NULL.
	row, err := tbl.Read(1)
	if err != nil {
		t.Fatalf("read record 1: %v", err)
	}
	id, okID := row.Get("ID")
	name, okName := row.Get("NAME")
	if !okID || !okName {
		t.Fatalf("record 1 fields missing: ID ok=%v NAME ok=%v", okID, okName)
	}
	if id != int32(0) {
		t.Fatalf("record 1 ID: got %v, want int32(0)", id)
	}
	if name != nil {
		t.Fatalf("record 1 NAME: got %v, want NULL (nil)", name)
	}
	// Record 0: ID NULL, NAME "Ada" — ASCII decodes identically under CP866.
	row, err = tbl.Read(0)
	if err != nil {
		t.Fatalf("read record 0: %v", err)
	}
	id, _ = row.Get("ID")
	name, _ = row.Get("NAME")
	if id != nil || name != "Ada" {
		t.Fatalf("record 0: got (%v, %v), want (nil, Ada)", id, name)
	}
}

// TestRowSurvivesCloseWithEncoding proves a decoded Row keeps its value
// after the table is closed.
func TestRowSurvivesCloseWithEncoding(t *testing.T) {
	path := filepath.Join("testdata", "cp866.db")
	tbl, err := gopxlib.Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	row, err := tbl.Read(0)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := tbl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if got, ok := row.Get("NAME"); !ok || got != "Привет" {
		t.Fatalf("after close: NAME got %v (ok=%v), want Привет", got, ok)
	}
}

// TestTwoTablesWithDifferentEncodings proves two tables with different
// code pages stay independent, read concurrently from two goroutines.
func TestTwoTablesWithDifferentEncodings(t *testing.T) {
	a := openEncodingFixture(t, "cp866.db")
	b := openEncodingFixture(t, "cp1251.db")
	check := func(label string, tbl *gopxlib.Table) {
		for i := range 100 {
			row, err := tbl.Read(0)
			if err != nil {
				t.Errorf("%s read %d: %v", label, i, err)
				return
			}
			if got, ok := row.Get("NAME"); !ok || got != "Привет" {
				t.Errorf("%s read %d: NAME = (%#v, %v), want (Привет, true)", label, i, got, ok)
				return
			}
		}
	}
	var wg sync.WaitGroup
	wg.Go(func() { check("cp866", a) })
	wg.Go(func() { check("cp1251", b) })
	wg.Wait()
}

// TestRowsSurfacesUndecodable proves Rows ends with the ErrUndecodable
// error instead of yielding a corrupted row.
func TestRowsSurfacesUndecodable(t *testing.T) {
	tbl := openEncodingFixture(t, "unknown.db")
	var rows []gopxlib.Row
	var errs []error
	for row, err := range tbl.Rows() {
		if err != nil {
			errs = append(errs, err)
			continue
		}
		rows = append(rows, row)
	}
	if len(rows) != 0 {
		t.Fatalf("rows before error: got %d, want 0", len(rows))
	}
	if len(errs) != 1 || !errors.Is(errs[0], gopxlib.ErrUndecodable) {
		t.Fatalf("errors: got %v, want exactly one wrapping ErrUndecodable", errs)
	}
}

// BenchmarkDecodeCyrillic measures one full read of the CP866 sample
// through the public API per iteration.
func BenchmarkDecodeCyrillic(b *testing.B) {
	tbl := openEncodingFixture(b, "cp866.db")
	for b.Loop() {
		row, err := tbl.Read(0)
		if err != nil {
			b.Fatal(err)
		}
		if v, ok := row.Get("NAME"); !ok || v != "Привет" {
			b.Fatalf("NAME = (%#v, %v), want (Привет, true)", v, ok)
		}
	}
}
