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
	if len(os.Args) == 3 && os.Args[1] == "meta" {
		if err := meta(os.Stdout, os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "insert" {
		if err := runInsert(os.Args[2], os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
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
		fmt.Fprintln(os.Stderr, "       pxprobe meta table.db")
		fmt.Fprintln(os.Stderr, "       pxprobe insert table.db")
		os.Exit(2)
	}
	if err := dump(os.Stdout, os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func meta(out io.Writer, path string) error {
	tbl, err := gopxlib.Open(path)
	if err != nil {
		return err
	}
	defer tbl.Close()
	m, err := tbl.Metadata()
	if err != nil {
		return err
	}
	lines := []string{
		fmt.Sprintf("format=%d (%s)", m.FormatVersion, formatVersion(m.FormatVersion)),
		fmt.Sprintf("codepage=%d", m.CodePage),
		fmt.Sprintf("sortorder=%d", m.SortOrder),
		fmt.Sprintf("encrypted=%d", map[bool]int{false: 0, true: 1}[m.Encrypted]),
		fmt.Sprintf("name=%s", displayText(m.TableName)),
		fmt.Sprintf("autoinc=%d", m.AutoIncCounter),
		fmt.Sprintf("records=%d", m.NumRecords),
		fmt.Sprintf("fields=%d", m.NumFields),
	}
	for _, l := range lines {
		if _, err := fmt.Fprintln(out, l); err != nil {
			return err
		}
	}
	return nil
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

// formatVersion maps the header format (tenths) to the Paradox release
// it denotes; values without a known release are reported as Unknown.
func formatVersion(v int) string {
	switch v {
	case 35:
		return "Paradox 3.5"
	case 40:
		return "Paradox 4.0"
	case 50:
		return "Paradox 5.0"
	case 70:
		return "Paradox 7.0"
	default:
		return "Unknown"
	}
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
