// Command consumer verifies gopxlib through its public API only.
//
// It is built and run from a separate Go module with a replace directive,
// so the build and the run exercise the same steps a downstream project
// would use. It never imports gopxlib internal packages.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/GvozdevAD/gopxlib"
)

func main() {
	dir := "testdata"
	if len(os.Args) == 2 {
		dir = os.Args[1]
	} else if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: consumer [testdata-dir]")
		os.Exit(2)
	}
	if err := run(dir); err != nil {
		fmt.Fprintln(os.Stderr, "consumer check failed:", err)
		os.Exit(1)
	}
}

func run(dir string) error {
	checks := []struct {
		name string
		fn   func() error
	}{
		{"people.db values", func() error { return people(dir) }},
		{"empty.db count and bounds", func() error { return empty(dir) }},
		{"missing file error", missingFile(dir)},
		{"row after close", func() error { return rowAfterClose(dir) }},
		{"attachments.db row 4 Memo and BLOB", func() error { return attachmentBLOB(dir) }},
	}
	for _, check := range checks {
		if err := check.fn(); err != nil {
			return fmt.Errorf("%s: %w", check.name, err)
		}
		fmt.Println("PASS", check.name)
	}
	fmt.Println("consumer: all checks passed")
	return nil
}

func people(dir string) error {
	tbl, err := gopxlib.Open(filepath.Join(dir, "people.db"))
	if err != nil {
		return err
	}
	defer tbl.Close()

	fields, err := tbl.Fields()
	if err != nil {
		return err
	}
	if len(fields) != 2 || fields[0].Name != "ID" || fields[0].Kind != gopxlib.KindLong || fields[0].Size != 4 ||
		fields[1].Name != "NAME" || fields[1].Kind != gopxlib.KindAlpha || fields[1].Size != 16 {
		return fmt.Errorf("unexpected fields %+v", fields)
	}
	count, err := tbl.Count()
	if err != nil {
		return err
	}
	if count != 3 {
		return fmt.Errorf("count = %d, want 3", count)
	}

	want := []struct {
		id   int32
		name string
	}{
		{13, "Ada"},
		{87, "Boris"},
		{50, "Clara"},
	}
	for i, w := range want {
		row, err := tbl.Read(i)
		if err != nil {
			return fmt.Errorf("read %d: %w", i, err)
		}
		id, ok := row.Get("ID")
		if !ok {
			return fmt.Errorf("row %d: missing ID", i)
		}
		v, isInt32 := id.(int32)
		if !isInt32 {
			return fmt.Errorf("row %d ID: %T, want int32", i, id)
		}
		name, ok := row.Get("NAME")
		if !ok {
			return fmt.Errorf("row %d: missing NAME", i)
		}
		s, isString := name.(string)
		if !isString {
			return fmt.Errorf("row %d NAME: %T, want string", i, name)
		}
		if v != w.id || s != w.name {
			return fmt.Errorf("row %d = (%d, %q), want (%d, %q)", i, v, s, w.id, w.name)
		}
	}
	return nil
}

func empty(dir string) error {
	tbl, err := gopxlib.Open(filepath.Join(dir, "empty.db"))
	if err != nil {
		return err
	}
	defer tbl.Close()

	fields, err := tbl.Fields()
	if err != nil {
		return err
	}
	if len(fields) != 1 {
		return fmt.Errorf("fields = %d, want 1", len(fields))
	}
	count, err := tbl.Count()
	if err != nil {
		return err
	}
	if count != 0 {
		return fmt.Errorf("count = %d, want 0", count)
	}
	if _, err := tbl.Read(0); !errors.Is(err, gopxlib.ErrOutOfRange) {
		return fmt.Errorf("Read(0) = %v, want ErrOutOfRange", err)
	}
	return nil
}

func missingFile(dir string) func() error {
	return func() error {
		tbl, err := gopxlib.Open(filepath.Join(dir, "absent-table.db"))
		if err == nil {
			tbl.Close()
			return errors.New("open absent table succeeded")
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("error %v, want fs.ErrNotExist", err)
		}
		return nil
	}
}

func rowAfterClose(dir string) error {
	tbl, err := gopxlib.Open(filepath.Join(dir, "people.db"))
	if err != nil {
		return err
	}
	row, err := tbl.Read(1)
	closeErr := tbl.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	name, ok := row.Get("NAME")
	if !ok || name != "Boris" {
		return fmt.Errorf("row after close NAME = (%v, %v), want (Boris, true)", name, ok)
	}
	return nil
}

func attachmentBLOB(dir string) error {
	tbl, err := gopxlib.Open(filepath.Join(dir, "attachments.db"))
	if err != nil {
		return err
	}
	defer tbl.Close()

	count, err := tbl.Count()
	if err != nil {
		return err
	}
	if count != 7 {
		return fmt.Errorf("count = %d, want 7", count)
	}
	row, err := tbl.Read(4)
	if err != nil {
		return err
	}
	const wantNote = "Запись 0123456789"
	if note, ok := row.Get("NOTE"); !ok || note != wantNote {
		return fmt.Errorf("NOTE = (%v, %v), want (%q, true)", note, ok, wantNote)
	}
	v, ok := row.Get("DATA")
	if !ok {
		return errors.New("missing DATA field")
	}
	data, isBytes := v.([]byte)
	if !isBytes {
		return fmt.Errorf("DATA: %T, want []byte", v)
	}
	want := largeAttachment()
	if !bytes.Equal(data, want) {
		off := 0
		for off < len(data) && off < len(want) && data[off] == want[off] {
			off++
		}
		return fmt.Errorf("DATA: got %d bytes, want %d bytes, first difference at %d", len(data), len(want), off)
	}
	return nil
}

// largeAttachment mirrors the row 4 reference from the project test suite
// (blob_test.go) and the testdata generator.
func largeAttachment() []byte {
	b := make([]byte, 5003)
	for i := range b {
		b[i] = byte(i*37 + 11)
	}
	b[0], b[2048], b[4096], b[5002] = 0, 0, 0, 0xff
	return b
}
