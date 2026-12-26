package gopxlib

import (
	"fmt"
	"iter"
)

// Rows visits the records of the table in file order, one record at a time,
// without loading the whole table into memory and without extra goroutines.
// Every iteration starts at record 0, so the returned function may be
// ranged over repeatedly and shared between independent iterators.
//
// A record inserted through the same Table may appear at a position pxlib
// chose by slot search, not necessarily the previous last index: pxlib
// reuses the first free slot it finds in file order (see Insert), so after
// an insert the new record may be at an index lower than the old count and
// the records after it shift by one. Locate inserted records by the number
// Insert returns, not by Count()-1.
//
// Each yielded Row is an independent snapshot: it stays readable after the
// iteration ends, after further iterations, and after Table.Close.
//
// A returned error ends the iteration and is yielded exactly once; no
// further rows or errors are produced after it. When the loop body breaks,
// the generator stops at once and reads no more records.
//
// If the table is closed before the first read, the only yield carries
// ErrClosed. If it is closed between rows, the next attempted read yields
// ErrClosed. Breaking the loop or finishing the last row causes no further
// reads.
//
// If the table is modified through the same Table (or a copy of it) while
// the iteration is running, the next step yields one ErrTableModified error
// and the iteration ends.
func (t *Table) Rows() iter.Seq2[Row, error] {
	return func(yield func(Row, error) bool) {
		if t == nil || t.t == nil {
			yield(Row{}, ErrClosed)
			return
		}
		count, err := t.Count()
		if err != nil {
			yield(Row{}, err)
			return
		}
		gen, err := t.t.Generation()
		if err != nil {
			yield(Row{}, err)
			return
		}
		for index := range count {
			if g, err := t.t.Generation(); err != nil {
				yield(Row{}, err)
				return
			} else if g != gen {
				yield(Row{}, fmt.Errorf("table was modified during iteration: %w", ErrTableModified))
				return
			}
			row, err := t.Read(index)
			if err != nil {
				yield(Row{}, err)
				return
			}
			if !yield(row, nil) {
				return
			}
		}
	}
}
