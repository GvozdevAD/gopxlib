package main

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/GvozdevAD/gopxlib"
)

// runInsert interactively appends one record to the table: it lists the
// fields, prompts for a value per field in on-disk order, and performs a
// single Insert call. Anything read before the call only validates; an
// interrupted or rejected input never touches the file. The final Close
// is checked: it performs the decisive flush for a record left pending
// by a failed write, so its failure is reported instead of dropped.
func runInsert(path string, in io.Reader) error {
	tbl, openErr := gopxlib.Open(path, gopxlib.WithWrite())
	if openErr != nil {
		return openErr
	}
	writeErr := runInsertOn(tbl, path, in)
	saved, err := resolveWriteClose(writeErr, tbl.Close())
	if saved {
		fmt.Println("the write call failed to persist the record, but the final close saved it")
	}
	return err
}

// runInsertOn performs the interactive insert on an already opened
// table; the caller owns the Close.
func runInsertOn(tbl *gopxlib.Table, path string, in io.Reader) error {
	fields, err := tbl.Fields()
	if err != nil {
		return err
	}
	count, err := tbl.Count()
	if err != nil {
		return err
	}
	fmt.Printf("%s: %d fields, %d records\n", path, len(fields), count)

	values := make([]any, len(fields))
	br := bufio.NewReader(in)
	for i, f := range fields {
		line, ok := promptField(os.Stdout, br, f)
		if !ok {
			fmt.Println("aborted before the write; table unchanged")
			return nil
		}
		v, err := parseFieldValue(f, line)
		if err != nil {
			return fmt.Errorf("field %d (%s): %v; aborted before the write, table unchanged", i+1, f.Name, err)
		}
		values[i] = v
	}

	n, err := tbl.Insert(values...)
	if err != nil {
		return insertFailureError(err)
	}
	fmt.Printf("inserted record %d\n", n)

	row, err := tbl.Read(n)
	if err != nil {
		return fmt.Errorf("read back record %d: %w", n, err)
	}
	for _, f := range fields {
		v, _ := row.Get(f.Name)
		fmt.Printf("  %-12s %s\n", f.Name, formatValue(f.Kind, v))
	}
	return nil
}

// insertFailureError wraps a failed insert, preserving the error chain so
// callers can still use errors.Is: a flush failure keeps the record
// pending in the table, every other rejection leaves the table unchanged.
func insertFailureError(err error) error {
	if errors.Is(err, gopxlib.ErrWriteFlush) {
		return fmt.Errorf("insert was not persisted: %w; the record stays pending until the table is closed", err)
	}
	return fmt.Errorf("insert rejected: %v; table unchanged", err)
}

// resolveWriteClose combines the result of the write attempt with the
// result of the final Close. Close performs the decisive flush for a
// record left pending by a failed write, so a pending record is saved
// only if Close succeeds, and a failed Close is reported on every path.
func resolveWriteClose(writeErr, closeErr error) (saved bool, err error) {
	if writeErr == nil {
		if closeErr != nil {
			return false, closeError(closeErr)
		}
		return false, nil
	}
	if !errors.Is(writeErr, gopxlib.ErrWriteFlush) {
		if closeErr != nil {
			return false, errors.Join(insertFailureError(writeErr), closeError(closeErr))
		}
		return false, insertFailureError(writeErr)
	}
	if closeErr != nil {
		return false, fmt.Errorf("insert was not persisted and the pending record was not saved: %w; %w", writeErr, closeError(closeErr))
	}
	return true, nil
}

// closeError reports a failed Close, preserving the error chain so
// callers can still use errors.Is.
func closeError(err error) error {
	return fmt.Errorf("close the table: %w", err)
}

// promptField prints the prompt for one field and reads one input line.
// It reports !ok on end-of-input (Ctrl-D / EOF) without an answer. A
// non-empty line at EOF is still accepted, keeping scripts that pipe
// "...last-value" without a trailing newline working, but the marker is
// printed so the input is visibly unfinished.
func promptField(out io.Writer, br *bufio.Reader, f gopxlib.Field) (string, bool) {
	if _, err := fmt.Fprintf(out, "%s [%s] (%s)> ", f.Name, f.Kind, fieldHint(f)); err != nil {
		return "", false
	}
	line, err := br.ReadString('\n')
	if err != nil && len(line) == 0 {
		fmt.Fprintln(out)
		return "", false
	}
	if err != nil {
		fmt.Fprintln(out, "(EOF: using the partial line as the answer)")
	}
	return strings.TrimSpace(line), true
}

// fieldHint describes the accepted input form for a field.
func fieldHint(f gopxlib.Field) string {
	switch f.Kind {
	case gopxlib.KindAlpha:
		return fmt.Sprintf("text, max %d bytes", f.Size)
	case gopxlib.KindShort:
		return "int16, empty = NULL"
	case gopxlib.KindLong:
		return "int32, empty = NULL"
	case gopxlib.KindAutoInc:
		return "int32 (NULL is rejected)"
	case gopxlib.KindLogical:
		return "y/n, empty = NULL"
	case gopxlib.KindNumber, gopxlib.KindCurrency:
		return "decimal, empty = NULL"
	case gopxlib.KindBCD:
		return fmt.Sprintf("decimal with exactly %d fractional digits", f.Scale)
	case gopxlib.KindBytes:
		return fmt.Sprintf("hex, exactly %d bytes (NULL is rejected)", f.Size)
	case gopxlib.KindDate:
		return "YYYY-MM-DD, empty = NULL"
	case gopxlib.KindTime:
		return "HH:MM:SS[.fff], 1-3 digits after the point"
	case gopxlib.KindTimestamp:
		return "YYYY-MM-DD HH:MM:SS[.fff], 1-3 digits after the point, UTC"
	default:
		return "unsupported for input"
	}
}

// parseFieldValue converts one input line for a field. An empty line is
// NULL; the write path decides which NULLs a field kind can keep.
func parseFieldValue(f gopxlib.Field, line string) (any, error) {
	if line == "" {
		return nil, nil
	}
	switch f.Kind {
	case gopxlib.KindAlpha:
		return line, nil
	case gopxlib.KindShort:
		n, err := strconv.ParseInt(line, 10, 16)
		if err != nil {
			return nil, fmt.Errorf("want an int16, got %q", line)
		}
		return int16(n), nil
	case gopxlib.KindLong, gopxlib.KindAutoInc:
		n, err := strconv.ParseInt(line, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("want an int32, got %q", line)
		}
		return int32(n), nil
	case gopxlib.KindLogical:
		switch strings.ToLower(line) {
		case "1", "y", "yes", "true":
			return true, nil
		case "0", "n", "no", "false":
			return false, nil
		default:
			return nil, fmt.Errorf("want y/n, got %q", line)
		}
	case gopxlib.KindNumber, gopxlib.KindCurrency:
		x, err := strconv.ParseFloat(line, 64)
		if err != nil {
			return nil, fmt.Errorf("want a decimal number, got %q", line)
		}
		return x, nil
	case gopxlib.KindBCD:
		return line, nil
	case gopxlib.KindBytes:
		b, err := hex.DecodeString(line)
		if err != nil {
			return nil, fmt.Errorf("want an even-length hex string, got %q", line)
		}
		return b, nil
	case gopxlib.KindDate:
		d, err := time.Parse("2006-01-02", line)
		if err != nil {
			return nil, fmt.Errorf("want YYYY-MM-DD, got %q", line)
		}
		return d, nil
	case gopxlib.KindTime:
		if err := checkFraction(line); err != nil {
			return nil, fmt.Errorf("want HH:MM:SS[.fff], 1-3 digits after the point, got %q", line)
		}
		d, err := time.Parse("15:04:05", line)
		if err != nil {
			return nil, fmt.Errorf("want HH:MM:SS[.fff], 1-3 digits after the point, got %q", line)
		}
		ms := time.Duration(d.Hour())*time.Hour + time.Duration(d.Minute())*time.Minute +
			time.Duration(d.Second())*time.Second + time.Duration(d.Nanosecond())
		return ms, nil
	case gopxlib.KindTimestamp:
		if err := checkFraction(line); err != nil {
			return nil, fmt.Errorf("want YYYY-MM-DD HH:MM:SS[.fff], 1-3 digits after the point, got %q", line)
		}
		d, err := time.Parse("2006-01-02 15:04:05", line)
		if err != nil {
			return nil, fmt.Errorf("want YYYY-MM-DD HH:MM:SS[.fff], 1-3 digits after the point, got %q", line)
		}
		return d, nil
	default:
		return nil, fmt.Errorf("field kind %s is not writable", f.Kind)
	}
}

// checkFraction accepts an optional fractional part of 1-3 decimal digits.
// time.Parse alone cannot be relied on here: a layout without a fraction
// silently accepts a fractional input of any length, truncating the value.
func checkFraction(line string) error {
	i := strings.LastIndexByte(line, '.')
	if i < 0 {
		return nil
	}
	frac := line[i+1:]
	if len(frac) == 0 || len(frac) > 3 {
		return fmt.Errorf("bad fractional digits")
	}
	for _, c := range frac {
		if c < '0' || c > '9' {
			return fmt.Errorf("non-digit in fraction")
		}
	}
	return nil
}
