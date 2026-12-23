package gopxlib

import "iter"

// Rows visits the records of the table in file order, one record at a time,
// without loading the whole table into memory and without extra goroutines.
// Every iteration starts at record 0, so the returned function may be
// ranged over repeatedly and shared between independent iterators.
//
// Each yielded Row is an independent snapshot: it stays readable after the
// iteration ends, after further iterations, and after Table.Close.
//
// A returned error ends the iteration and is yielded exactly once; no
// further rows or errors are produced after it. When the loop body breaks,
// the generator stops at once and reads no more records.
//
// If the table is closed before the first read, the only yield carries ErrClosed.
// If it is closed between rows, the next attempted read yields ErrClosed.
// Breaking the loop or finishing the last row causes no further reads.
func (t *Table) Rows() iter.Seq2[Row, error] {
	return func(yield func(Row, error) bool) {
		count, err := t.Count()
		if err != nil {
			yield(Row{}, err)
			return
		}
		for index := range count {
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
