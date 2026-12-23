package gopxlib_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"sync"
	"testing"
	"time"

	gopxlib "github.com/GvozdevAD/gopxlib"
)

func idsOf(t *testing.T, rows ...gopxlib.Row) []int32 {
	t.Helper()
	ids := make([]int32, 0, len(rows))
	for _, row := range rows {
		id, ok := row.Get("ID")
		if !ok {
			t.Fatal("row misses ID")
		}
		v, ok := id.(int32)
		if !ok {
			t.Fatalf("ID: got %T, want int32", id)
		}
		ids = append(ids, v)
	}
	return ids
}

// TestRowsWalksPeopleInOrder iterates the whole table and pins file order
// and values. Swapping rows, reordering them, or yielding an error must
// fail here.
func TestRowsWalksPeopleInOrder(t *testing.T) {
	tbl := openFixture(t, "people.db")
	var rows []gopxlib.Row
	for row, err := range tbl.Rows() {
		if err != nil {
			t.Fatalf("walk: %v", err)
		}
		rows = append(rows, row)
	}
	want := []int32{13, 87, 50}
	if got := idsOf(t, rows...); !reflect.DeepEqual(got, want) {
		t.Fatalf("IDs in order: got %v, want %v", got, want)
	}
}

// TestRowsEmptyTableYieldsNothing pins the empty-table case: zero yields,
// no error.
func TestRowsEmptyTableYieldsNothing(t *testing.T) {
	tbl := openFixture(t, "empty.db")
	steps := 0
	for _, err := range tbl.Rows() {
		if err != nil {
			t.Fatalf("empty table: %v", err)
		}
		steps++
	}
	if steps != 0 {
		t.Fatalf("empty table: got %d yields, want 0", steps)
	}
}

// TestRowsStopsAfterBreak breaks after the first record and requires
// exactly one yielded row. Continuing to read records after a break must
// fail here.
func TestRowsStopsAfterBreak(t *testing.T) {
	tbl := openFixture(t, "people.db")
	seen := 0
	for range tbl.Rows() {
		seen++
		break
	}
	if seen != 1 {
		t.Fatalf("after break: got %d rows, want 1", seen)
	}
}

// TestRowsStopsWhenYieldReturnsFalse calls the generator directly and
// requires exactly one yield call. Ignoring the boolean result of yield and
// keeping the loop going must fail here.
func TestRowsStopsWhenYieldReturnsFalse(t *testing.T) {
	tbl := openFixture(t, "people.db")
	it := tbl.Rows()
	calls := 0
	var first gopxlib.Row
	it(func(row gopxlib.Row, err error) bool {
		calls++
		if calls > 1 {
			t.Error("the generator called yield again after it returned false")
			return false
		}
		if err != nil {
			t.Errorf("first yield: %v", err)
			return false
		}
		first = row
		return false
	})
	if calls != 1 {
		t.Fatalf("yield calls: got %d, want exactly 1", calls)
	}
	id, ok := first.Get("ID")
	if !ok || id != int32(13) {
		t.Fatalf("first row ID: got %#v (ok=%v), want int32(13)", id, ok)
	}
}

// TestRowsReiteratesSameTable ranges the same table twice in a row and
// requires the full sequence each time.
func TestRowsReiteratesSameTable(t *testing.T) {
	tbl := openFixture(t, "people.db")
	for pass := range 2 {
		var rows []gopxlib.Row
		for row, err := range tbl.Rows() {
			if err != nil {
				t.Fatalf("pass %d: %v", pass, err)
			}
			rows = append(rows, row)
		}
		want := []int32{13, 87, 50}
		if got := idsOf(t, rows...); !reflect.DeepEqual(got, want) {
			t.Fatalf("pass %d: got %v, want %v", pass, got, want)
		}
	}
}

// TestRowsReiteratesSavedIterator saves the iterator function once and
// ranges it twice. A single-use iterator must fail here.
func TestRowsReiteratesSavedIterator(t *testing.T) {
	tbl := openFixture(t, "people.db")
	it := tbl.Rows()
	for pass := range 2 {
		var rows []gopxlib.Row
		for row, err := range it {
			if err != nil {
				t.Fatalf("pass %d: %v", pass, err)
			}
			rows = append(rows, row)
		}
		want := []int32{13, 87, 50}
		if got := idsOf(t, rows...); !reflect.DeepEqual(got, want) {
			t.Fatalf("pass %d: got %v, want %v", pass, got, want)
		}
	}
}

// TestRowsTwoIndependentIterators creates two iterators over the same
// table, consumes one row of the first, then walks the second and the first
// again, both fully. A shared cursor or any other state between the two
// iterators must fail here.
func TestRowsTwoIndependentIterators(t *testing.T) {
	tbl := openFixture(t, "people.db")
	a := tbl.Rows()
	b := tbl.Rows()

	var firstA gopxlib.Row
	consumed := false
	for row, err := range a {
		if err != nil {
			t.Fatalf("iterator A (partial): %v", err)
		}
		firstA = row
		consumed = true
		break
	}
	if !consumed {
		t.Fatal("iterator A yielded no row")
	}
	if id, ok := firstA.Get("ID"); !ok || id != int32(13) {
		t.Fatalf("first row of A: got %#v (ok=%v), want int32(13)", id, ok)
	}

	want := []int32{13, 87, 50}
	iters := map[string]iter.Seq2[gopxlib.Row, error]{"B": b, "A again": a}
	for name, it := range iters {
		var rows []gopxlib.Row
		for row, err := range it {
			if err != nil {
				t.Fatalf("iterator %s: %v", name, err)
			}
			rows = append(rows, row)
		}
		if got := idsOf(t, rows...); !reflect.DeepEqual(got, want) {
			t.Fatalf("iterator %s: got %v, want %v", name, got, want)
		}
	}
}

// TestRowsConcurrentIterationsDoNotInterfere walks the same table with two
// iterators from two goroutines at once. A shared cursor, a shared record
// buffer, or a deadlock must fail here.
func TestRowsConcurrentIterationsDoNotInterfere(t *testing.T) {
	tbl := openFixture(t, "people.db")
	want := []int32{13, 87, 50}
	errCh := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			var rows []gopxlib.Row
			for row, err := range tbl.Rows() {
				if err != nil {
					errCh <- fmt.Errorf("iteration: %w", err)
					return
				}
				rows = append(rows, row)
			}
			ids := make([]int32, 0, len(rows))
			for _, row := range rows {
				id, ok := row.Get("ID")
				if !ok {
					errCh <- errors.New("row misses ID")
					return
				}
				v, ok := id.(int32)
				if !ok {
					errCh <- fmt.Errorf("ID: got %T, want int32", id)
					return
				}
				ids = append(ids, v)
			}
			if !reflect.DeepEqual(ids, want) {
				errCh <- fmt.Errorf("IDs: got %v, want %v", ids, want)
				return
			}
			errCh <- nil
		})
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestRowsClosedTableYieldsErrClosedOnce closes the table first and
// requires exactly one yield carrying ErrClosed.
func TestRowsClosedTableYieldsErrClosedOnce(t *testing.T) {
	tbl, err := gopxlib.Open("testdata/people.db")
	if err != nil {
		t.Fatal(err)
	}
	if err := tbl.Close(); err != nil {
		t.Fatal(err)
	}
	yields := 0
	var cerr error
	for _, err := range tbl.Rows() {
		yields++
		cerr = err
		if yields > 1 {
			t.Fatal("the closed table yielded more than one error")
		}
		if !errors.Is(err, gopxlib.ErrClosed) {
			t.Fatalf("closed table: got %v, want ErrClosed", err)
		}
	}
	if yields != 1 {
		t.Fatalf("closed table: got %d yields, want 1 (error %v)", yields, cerr)
	}
}

// TestRowsCloseInsideLoopDoesNotDeadlock closes the table from inside the
// loop body. Holding the table lock across a yield must hang here and fail
// the test within the guard timeout instead of the whole test binary.
func TestRowsCloseInsideLoopDoesNotDeadlock(t *testing.T) {
	tbl := openFixture(t, "people.db")
	errCh := make(chan error, 1)
	go func() {
		errCh <- func() error {
			seen := 0
			for range tbl.Rows() {
				seen++
				if seen == 2 {
					if err := tbl.Close(); err != nil {
						return err
					}
					break
				}
			}
			if seen != 2 {
				return fmt.Errorf("rows before close: got %d, want 2", seen)
			}
			if _, cerr := tbl.Count(); !errors.Is(cerr, gopxlib.ErrClosed) {
				return fmt.Errorf("count after close: got %v, want ErrClosed", cerr)
			}
			return nil
		}()
	}()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("deadlock: the loop with Close inside did not finish within 10s")
	}
}

// TestRowsCountInsideLoopDoesNotDeadlock calls Count from inside the loop
// body on every iteration. Holding the table lock across a yield must hang
// here and fail the test within the guard timeout instead of the whole test
// binary.
func TestRowsCountInsideLoopDoesNotDeadlock(t *testing.T) {
	tbl := openFixture(t, "people.db")
	errCh := make(chan error, 1)
	go func() {
		errCh <- func() error {
			steps := 0
			for range tbl.Rows() {
				n, err := tbl.Count()
				if err != nil {
					return err
				}
				if n != 3 {
					return fmt.Errorf("count inside loop: got %d, want 3", n)
				}
				steps++
			}
			if steps != 3 {
				return fmt.Errorf("rows visited: got %d, want 3", steps)
			}
			return nil
		}()
	}()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("deadlock: the loop with Count inside did not finish within 10s")
	}
}

// TestRowsReadErrorStopsIteration makes the last record unreadable and then
// requires the two good rows first, exactly one error, and nothing after it.
//
// pxlib caches whole data blocks and zero-pads a short read instead of
// failing, so merely truncating the file yields a garbage record rather than
// an error. A deterministic read error is produced by shrinking the first
// data block's addDataSize field: the header still reports three records
// (Count()==3), but the block only addresses the first two, so the third
// read returns a real "record not found" error from pxlib.
func TestRowsReadErrorStopsIteration(t *testing.T) {
	data := readFile(t, "testdata/people.db")

	// Paradox header layout (little-endian): recordSize at 0, headerSize at 2.
	// The first data block head follows the header: nextBlock(2), prevBlock(2),
	// then addDataSize(2) — the number of data bytes the block holds.
	if len(data) < 8 {
		t.Fatal("fixture too small")
	}
	recordSize := int(binary.LittleEndian.Uint16(data[0:2]))
	headerSize := int(binary.LittleEndian.Uint16(data[2:4]))
	addSize := headerSize + 4 // offset of addDataSize in the first data block
	if addSize+2 > len(data) {
		t.Fatal("fixture too small for data block head")
	}
	if recordSize == 0 {
		t.Fatal("fixture changed: recordSize is 0")
	}

	// Keep exactly two records addressable: addDataSize = recordSize covers
	// record 0 (0<=rs) and record 1 (rs<=rs) but not record 2 (2rs>rs).
	binary.LittleEndian.PutUint16(data[addSize:addSize+2], uint16(recordSize))
	path := writeCopy(t, data)

	tbl, err := gopxlib.Open(path)
	if err != nil {
		t.Fatalf("open corrupted copy: %v", err)
	}
	defer tbl.Close()

	count, err := tbl.Count()
	if err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("corrupted copy: got %d records, want 3", count)
	}

	var rows []gopxlib.Row
	var errs []error
	for row, err := range tbl.Rows() {
		if err != nil {
			errs = append(errs, err)
			continue
		}
		rows = append(rows, row)
	}
	if len(errs) != 1 {
		t.Fatalf("errors: got %d (%v), want exactly 1", len(errs), errs)
	}
	if got := idsOf(t, rows...); !reflect.DeepEqual(got, []int32{13, 87}) {
		t.Fatalf("rows before the error: got %v, want [13 87]", got)
	}
}

// TestSavedRowAvailableAfterIteration breaks the loop after the first row
// and reads that row after the iteration has ended. A row that dies with
// the iteration must fail here.
func TestSavedRowAvailableAfterIteration(t *testing.T) {
	tbl := openFixture(t, "people.db")
	var saved gopxlib.Row
	for row, err := range tbl.Rows() {
		if err != nil {
			t.Fatal(err)
		}
		saved = row
		break
	}
	id, ok := saved.Get("ID")
	name, okName := saved.Get("NAME")
	if !ok || !okName {
		t.Fatalf("saved row misses fields (ID ok=%v, NAME ok=%v)", ok, okName)
	}
	if id != int32(13) || name != "Ada" {
		t.Fatalf("saved row after iteration: got (%v, %v), want (13, Ada)", id, name)
	}
}

// TestRowsNullsTableValues walks nulls.db through Rows and pins every NULL
// and value, including a zero Long.
func TestRowsNullsTableValues(t *testing.T) {
	tbl := openFixture(t, "nulls.db")
	want := [][2]any{
		{nil, "Ada"},
		{int32(0), nil},
		{nil, nil},
		{int32(-13), "Neg"},
	}
	var got [][2]any
	for row, err := range tbl.Rows() {
		if err != nil {
			t.Fatal(err)
		}
		id, okID := row.Get("ID")
		name, okName := row.Get("NAME")
		if !okID || !okName {
			t.Fatal("row misses fields")
		}
		got = append(got, [2]any{id, name})
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("nulls via Rows: got %v, want %v", got, want)
	}
}

// BenchmarkRows walks people.db through Rows once per loop.
func BenchmarkRows(b *testing.B) {
	b.ReportAllocs()
	tbl, err := gopxlib.Open("testdata/people.db")
	if err != nil {
		b.Fatal(err)
	}
	defer tbl.Close()
	count, err := tbl.Count()
	if err != nil || count != 3 {
		b.Fatalf("people.db fixture: %v (%d records)", err, count)
	}
	b.ResetTimer()
	var sum int32
	for b.Loop() {
		sum = 0
		for row, err := range tbl.Rows() {
			if err != nil {
				b.Fatal(err)
			}
			id, ok := row.Get("ID")
			if !ok {
				b.Fatal("row misses ID")
			}
			sum += id.(int32)
		}
	}
	if sum != 13+87+50 {
		b.Fatalf("unexpected sum %d, want %d", sum, 13+87+50)
	}
}

func TestRowsCloseThenContinue(t *testing.T) {
	tbl := openFixture(t, "people.db")
	var calls int
	for row, err := range tbl.Rows() {
		calls++
		switch calls {
		case 1:
			id, ok := row.Get("ID")
			if err != nil || !ok || id != int32(13) {
				t.Fatalf("first row: ID=%v, err=%v", id, err)
			}
			if err := tbl.Close(); err != nil {
				t.Fatal(err)
			}
		case 2:
			if !errors.Is(err, gopxlib.ErrClosed) {
				t.Fatalf("after Close: got %v, want ErrClosed", err)
			}
		default:
			t.Fatal("iteration continued after ErrClosed")
		}
	}
	if calls != 2 {
		t.Fatalf("got %d calls, want a row and one ErrClosed", calls)
	}
}
