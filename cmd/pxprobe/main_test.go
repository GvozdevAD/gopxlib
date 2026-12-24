package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GvozdevAD/gopxlib"
)

func TestFormatValue(t *testing.T) {
	for _, tc := range []struct {
		kind  gopxlib.Kind
		value any
		want  string
	}{
		{gopxlib.KindAlpha, nil, "NULL"},
		{gopxlib.KindAlpha, "NULL", `"NULL"`},
		{gopxlib.KindAlpha, "Привет", "Привет"},
		{gopxlib.KindAlpha, "\x1b[31m", `"\x1b[31m"`},
		{gopxlib.KindAlpha, "", `""`},
		{gopxlib.KindAlpha, " a ", `" a "`},
		{gopxlib.KindAlpha, `"NULL"`, `"\"NULL\""`},
		{gopxlib.KindAlpha, "a\nrecord 9", `"a\nrecord 9"`},
		{gopxlib.KindBytes, []byte{0, 255, 1}, "00ff01"},
		{gopxlib.KindDate, time.Time{}, "0001-01-01"},
		{gopxlib.KindTime, 24*time.Hour - time.Millisecond, "23:59:59.999"},
		{gopxlib.KindTimestamp, time.Date(2000, 2, 29, 12, 34, 56, 789000000, time.UTC), "2000-02-29 12:34:56.789"},
	} {
		if got := formatValue(tc.kind, tc.value); got != tc.want {
			t.Errorf("%s %#v: got %q, want %q", tc.kind, tc.value, got, tc.want)
		}
	}
}

type stoppedWriter struct{ left int }

func (w *stoppedWriter) Write(b []byte) (int, error) {
	if w.left == 0 {
		return 0, io.ErrClosedPipe
	}
	w.left--
	return len(b), nil
}

func TestDumpStopsOnOutputError(t *testing.T) {
	for _, n := range []int{0, 1, 2, 8} {
		w := &stoppedWriter{left: n}
		if err := dump(w, "../../testdata/people.db"); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("error after %d writes: %v, want closed pipe", n, err)
		}
	}
}

func TestDumpEscapesFieldNamesAndValues(t *testing.T) {
	data, err := os.ReadFile("../../testdata/people.db")
	if err != nil {
		t.Fatal(err)
	}
	original := string(data)
	if !strings.Contains(original, "NAME\x00") || !strings.Contains(original, "Ada\x00") {
		t.Fatal("unexpected fixture")
	}
	edited := strings.Replace(original, "NAME\x00", "N\nME\x00", 1)
	edited = strings.Replace(edited, "Ada\x00", "A\nB\x00", 1)
	p := filepath.Join(t.TempDir(), "example.db")
	if err := os.WriteFile(p, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := dump(&out, p); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "\n") != 10 || !strings.Contains(out.String(), `"N\nME"  "A\nB"`) {
		t.Errorf("unexpected dump %q", out.String())
	}
}
