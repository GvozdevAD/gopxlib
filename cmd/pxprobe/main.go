// Command pxprobe verifies the pxlib link and inspects a Paradox table.
package main

import (
	"fmt"
	"os"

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
	path := os.Args[1]
	t, err := native.OpenTable(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fields, err := t.Fields()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		_ = t.Close()
		os.Exit(1)
	}
	records, err := t.Count()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		_ = t.Close()
		os.Exit(1)
	}
	if err := t.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("fields=%d records=%d\n", len(fields), records)
}
