package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GvozdevAD/gopxlib"
)

func TestInsertFailureError(t *testing.T) {
	flush := gopxlib.ErrWriteFlush
	rejected := errors.New("pxlib rejected the call")
	cases := []struct {
		err    error
		want   string
		wantIs bool
	}{
		{flush, "insert was not persisted: " + flush.Error() + "; the record stays pending until the table is closed", true},
		{fmt.Errorf("insert: %w", flush), "insert was not persisted: insert: " + flush.Error() + "; the record stays pending until the table is closed", true},
		{rejected, "insert rejected: pxlib rejected the call; table unchanged", false},
	}
	for _, tc := range cases {
		got := insertFailureError(tc.err)
		if got.Error() != tc.want {
			t.Errorf("%v: got\n%q\nwant\n%q", tc.err, got, tc.want)
		}
		if is := errors.Is(got, gopxlib.ErrWriteFlush); is != tc.wantIs {
			t.Errorf("%v: errors.Is(ErrWriteFlush) = %v, want %v", tc.err, is, tc.wantIs)
		}
	}
}

func TestCloseError(t *testing.T) {
	base := fmt.Errorf("close: %w", gopxlib.ErrCloseFlush)
	got := closeError(base)
	want := "close the table: close: " + gopxlib.ErrCloseFlush.Error()
	if got.Error() != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	if !errors.Is(got, gopxlib.ErrCloseFlush) {
		t.Errorf("errors.Is(ErrCloseFlush) = false, want true: %v", got)
	}
}

// resolveWriteClose must never drop the result of Close: on the pending
// path (a failed flush in the write call) only a successful Close saves
// the record, and a failed Close must be reported on every path.
func TestResolveWriteCloseReportsClose(t *testing.T) {
	flush := fmt.Errorf("insert: %w", gopxlib.ErrWriteFlush)
	rejected := fmt.Errorf("insert: %w", gopxlib.ErrInvalidValue)
	closeFailed := fmt.Errorf("close: %w", gopxlib.ErrCloseFlush)

	// A pending record whose final Close also failed: the record is not
	// saved, and both reasons must be visible with the chains intact.
	saved, err := resolveWriteClose(flush, closeFailed)
	if saved {
		t.Error("record reported saved, but the final Close failed")
	}
	if err == nil || !errors.Is(err, gopxlib.ErrWriteFlush) || !errors.Is(err, gopxlib.ErrCloseFlush) {
		t.Errorf("got %v; want both ErrWriteFlush and ErrCloseFlush in the chain", err)
	}

	// A pending record whose final Close succeeded: Close performs the
	// decisive flush, so the record was saved.
	saved, err = resolveWriteClose(flush, nil)
	if !saved || err != nil {
		t.Errorf("got (saved=%v, err=%v); want (true, nil)", saved, err)
	}

	// A rejected write leaves no pending record: the existing message is
	// kept (the rejected branch of insertFailureError does not unwrap the
	// reason, by design), and a clean Close adds no error.
	saved, err = resolveWriteClose(rejected, nil)
	if saved || !strings.Contains(err.Error(), "insert rejected") {
		t.Errorf("got (saved=%v, err=%v); want the plain rejection", saved, err)
	}

	// A rejected write with a failed Close: the Close error must not be
	// swallowed either, and its chain must stay intact.
	saved, err = resolveWriteClose(rejected, closeFailed)
	if saved || !strings.Contains(err.Error(), "insert rejected") || !errors.Is(err, gopxlib.ErrCloseFlush) {
		t.Errorf("got (saved=%v, err=%v); want the rejection plus ErrCloseFlush in the chain", saved, err)
	}
}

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

func copyFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunInsertAppendsRecord(t *testing.T) {
	p := copyFixture(t, "people.db")
	if err := runInsert(p, strings.NewReader("42\nDana\n")); err != nil {
		t.Fatalf("runInsert: %v", err)
	}
	ro, err := gopxlib.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	count, err := ro.Count()
	if err != nil || count != 4 {
		t.Fatalf("count: got %d, %v; want 4", count, err)
	}
	row, err := ro.Read(3)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := row.Get("ID"); id != int32(42) {
		t.Fatalf("ID: got %v, want 42", id)
	}
	if name, _ := row.Get("NAME"); name != "Dana" {
		t.Fatalf("NAME: got %v, want Dana", name)
	}
}

func TestRunInsertAbortBeforeWrite(t *testing.T) {
	p := copyFixture(t, "people.db")
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// One value, then end-of-input: the record must not be written.
	if err := runInsert(p, strings.NewReader("42\n")); err != nil {
		t.Fatalf("abort is not an error: %v", err)
	}
	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("table file changed after an aborted insert")
	}
	ro, err := gopxlib.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if count, err := ro.Count(); err != nil || count != 3 {
		t.Fatalf("count: got %d, %v; want 3", count, err)
	}
}

func TestRunInsertRejectsBadValue(t *testing.T) {
	p := copyFixture(t, "people.db")
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	err = runInsert(p, strings.NewReader("not-a-number\nDana\n"))
	if err == nil {
		t.Fatal("bad value accepted")
	}
	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("table file changed after a rejected insert")
	}
}

func TestParseFieldValue(t *testing.T) {
	for _, tc := range []struct {
		kind gopxlib.Kind
		line string
		want any
	}{
		{gopxlib.KindAlpha, "", nil},
		{gopxlib.KindAlpha, "Привет", "Привет"},
		{gopxlib.KindShort, "7", int16(7)},
		{gopxlib.KindShort, "-32767", int16(-32767)},
		{gopxlib.KindLong, "2147483647", int32(2147483647)},
		{gopxlib.KindAutoInc, "5", int32(5)},
		{gopxlib.KindLogical, "y", true},
		{gopxlib.KindLogical, "0", false},
		{gopxlib.KindNumber, "0.5", 0.5},
		{gopxlib.KindCurrency, "-1.25", -1.25},
		{gopxlib.KindBCD, "12.3456", "12.3456"},
		{gopxlib.KindBytes, "00ff01", []byte{0, 255, 1}},
		{gopxlib.KindDate, "2000-02-29", time.Date(2000, 2, 29, 0, 0, 0, 0, time.UTC)},
		{gopxlib.KindTime, "12:34:56.789", 12*time.Hour + 34*time.Minute + 56*time.Second + 789*time.Millisecond},
		{gopxlib.KindTime, "12:34:56.5", 12*time.Hour + 34*time.Minute + 56*time.Second + 500*time.Millisecond},
		{gopxlib.KindTime, "12:34:56.55", 12*time.Hour + 34*time.Minute + 56*time.Second + 550*time.Millisecond},
		{gopxlib.KindTime, "00:00:00", time.Duration(0)},
		{gopxlib.KindTimestamp, "2000-02-29 12:34:56.789", time.Date(2000, 2, 29, 12, 34, 56, 789000000, time.UTC)},
		{gopxlib.KindTimestamp, "2000-02-29 12:34:56.5", time.Date(2000, 2, 29, 12, 34, 56, 500000000, time.UTC)},
	} {
		got, err := parseFieldValue(gopxlib.Field{Kind: tc.kind}, tc.line)
		if err != nil {
			t.Errorf("%s %q: %v", tc.kind, tc.line, err)
			continue
		}
		if !equalValues(got, tc.want) {
			t.Errorf("%s %q: got %#v, want %#v", tc.kind, tc.line, got, tc.want)
		}
	}
	for _, line := range []string{"", "abc"} {
		if _, err := parseFieldValue(gopxlib.Field{Kind: gopxlib.KindShort}, line); err == nil && line != "" {
			t.Errorf("int16 %q: accepted, want an error", line)
		}
	}
	// Four fractional digits stay rejected: no layout covers them.
	for _, tc := range []struct {
		kind gopxlib.Kind
		line string
	}{
		{gopxlib.KindTime, "12:34:56.5555"},
		{gopxlib.KindTimestamp, "2000-02-29 12:34:56.5555"},
	} {
		if _, err := parseFieldValue(gopxlib.Field{Kind: tc.kind}, tc.line); err == nil {
			t.Errorf("%s %q: accepted, want an error", tc.kind, tc.line)
		}
	}
}

func TestPromptFieldEOFPartial(t *testing.T) {
	f := gopxlib.Field{Name: "TIME", Kind: gopxlib.KindTime}
	var out strings.Builder
	line, ok := promptField(&out, bufio.NewReader(strings.NewReader("123")), f)
	if !ok || line != "123" {
		t.Fatalf("partial input at EOF = (%q, %v), want (\"123\", true)", line, ok)
	}
	if !strings.Contains(out.String(), "(EOF: using the partial line as the answer)") {
		t.Fatalf("output %q does not mark the partial EOF line", out.String())
	}
	out.Reset()
	line, ok = promptField(&out, bufio.NewReader(strings.NewReader("")), f)
	if ok || line != "" {
		t.Fatalf("empty input at EOF = (%q, %v), want (\"\", false)", line, ok)
	}
}

func equalValues(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if ab, ok := a.([]byte); ok {
		bb, ok := b.([]byte)
		return ok && string(ab) == string(bb)
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}
