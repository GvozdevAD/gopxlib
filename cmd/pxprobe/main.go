// Command pxprobe verifies the pxlib link and inspects a Paradox table.
package main

import (
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/GvozdevAD/gopxlib"
	"github.com/GvozdevAD/gopxlib/internal/native"
)

func main() {
	switch len(os.Args) {
	case 1:
		fmt.Println("pxlib", native.Version())
		return
	case 2:
	default:
		fmt.Fprintln(os.Stderr, "usage: pxprobe [table.db]")
		os.Exit(2)
	}
	if err := dump(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func dump(path string) error {
	tbl, err := gopxlib.Open(path)
	if err != nil {
		return err
	}
	defer tbl.Close()

	fields, err := tbl.Fields()
	if err != nil {
		return err
	}
	count, err := tbl.Count()
	if err != nil {
		return err
	}
	fmt.Printf("fields=%d records=%d\n", len(fields), count)

	width := 0
	for _, f := range fields {
		if n := utf8.RuneCountInString(f.Name); n > width {
			width = n
		}
	}

	i := 0
	for row, err := range tbl.Rows() {
		if err != nil {
			return err
		}
		fmt.Printf("record %d\n", i)
		for _, f := range fields {
			v, _ := row.Get(f.Name)
			pad := width - utf8.RuneCountInString(f.Name)
			fmt.Printf("%s%s  %s\n", f.Name, strings.Repeat(" ", pad), formatValue(f.Kind, v))
		}
		i++
	}
	return nil
}

func formatValue(kind gopxlib.Kind, v any) string {
	if v == nil {
		return "NULL"
	}
	switch x := v.(type) {
	case time.Time:
		if kind == gopxlib.KindDate {
			return x.Format("2006-01-02")
		}
		return x.Format("2006-01-02 15:04:05.000")
	case time.Duration:
		ms := x.Milliseconds()
		h := ms / 3_600_000
		ms %= 3_600_000
		m := ms / 60_000
		ms %= 60_000
		s := ms / 1000
		ms %= 1000
		return fmt.Sprintf("%02d:%02d:%02d.%03d", h, m, s, ms)
	case []byte:
		return fmt.Sprintf("%x", x)
	default:
		return fmt.Sprint(x)
	}
}
