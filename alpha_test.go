package gopxlib_test

import (
	"reflect"
	"testing"
)

// TestReadAlphaKeepsSignificantSpaces walks alpha.db and checks each row as
// stored: trailing and leading spaces are significant, an empty field is
// NULL, and a field filled to its full length (no NUL padding) returns all
// its characters. Trimming trailing spaces must fail here.
func TestReadAlphaKeepsSignificantSpaces(t *testing.T) {
	tbl := openFixture(t, "alpha.db")
	count, err := tbl.Count()
	if err != nil {
		t.Fatal(err)
	}
	if count != 6 {
		t.Fatalf("alpha.db: got %d records, want 6", count)
	}
	want := []any{
		"Ada  ",  // trailing spaces are significant
		"  Ada",  // leading spaces are significant
		"   ",    // spaces only
		"Ada",    // NUL padding is not part of the value
		nil,      // NULL alpha field
		"ABCDEF", // full six-character field without a NUL
	}
	for i, w := range want {
		row := getRow(t, tbl, i)
		got, ok := row.Get("NAME")
		if !ok {
			t.Fatalf("record %d: NAME missing", i)
		}
		if !reflect.DeepEqual(got, w) {
			t.Fatalf("record %d NAME: got %#v, want %#v", i, got, w)
		}
	}
}

// TestReadAlphaNullIsNilAndTrue pins the NULL distinction for Alpha: a NULL
// field must be (nil, true), never (nil, false) or ("", true).
func TestReadAlphaNullIsNilAndTrue(t *testing.T) {
	tbl := openFixture(t, "alpha.db")
	row := getRow(t, tbl, 4)
	got, ok := row.Get("NAME")
	if got != nil || !ok {
		t.Fatalf("record 4 NAME: got (%#v, %v), want (nil, true)", got, ok)
	}
}
