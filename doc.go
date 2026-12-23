// Package gopxlib reads Paradox database tables from Go.
//
// Open a table, read its contents, and release the underlying pxlib
// resources:
//
//	table, err := gopxlib.Open("people.db")
//	if err != nil {
//	    // report err
//	}
//	defer table.Close()
//	count, err := table.Count()
//	for row, err := range table.Rows() {
//	    // use row; err ends the loop
//	}
//
// Tables are opened read-only. This release provides Open, Count, Fields,
// Read, Rows, and Close.
//
// gopxlib is licensed under GPL-2.0-or-later. See LICENSE and NOTICE.
package gopxlib
