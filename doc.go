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
//
// Tables are opened read-only. This release provides Open, Count, Fields,
// Read, and Close; record iteration arrives in a later release.
package gopxlib
