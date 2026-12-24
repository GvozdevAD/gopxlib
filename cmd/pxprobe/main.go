// Command pxprobe verifies the pxlib link and inspects a Paradox table.
package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/GvozdevAD/gopxlib"
	"github.com/GvozdevAD/gopxlib/internal/native"
)

func main() {
	switch len(os.Args) {
	case 1:
		if _, err := fmt.Fprintln(os.Stdout, "pxlib", native.Version()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	case 2:
	default:
		fmt.Fprintln(os.Stderr, "usage: pxprobe [table.db]")
		os.Exit(2)
	}
	if err := dump(os.Stdout, os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func dump(out io.Writer, path string) error {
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
	if _, err := fmt.Fprintf(out, "fields=%d records=%d\n", len(fields), count); err != nil {
		return err
	}

	width := 0
	labels := make([]string, len(fields))
	for j, f := range fields {
		labels[j] = displayText(f.Name)
		if n := utf8.RuneCountInString(labels[j]); n > width {
			width = n
		}
	}

	i := 0
	for row, err := range tbl.Rows() {
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "record %d\n", i); err != nil {
			return err
		}
		for j, f := range fields {
			v, _ := row.Get(f.Name)
			pad := width - utf8.RuneCountInString(labels[j])
			if _, err := fmt.Fprintf(out, "%s%s  %s\n", labels[j], strings.Repeat(" ", pad), formatValue(f.Kind, v)); err != nil {
				return err
			}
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
	case string:
		return displayText(x)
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

// Keep each field on one terminal line and distinguish text from NULL.
func displayText(s string) string {
	if s == "" || s == "NULL" || strings.HasPrefix(s, `"`) || strings.TrimSpace(s) != s {
		return strconv.Quote(s)
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return strconv.Quote(s)
		}
	}
	return s
}
