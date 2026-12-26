// Package gopxlib reads and writes Paradox database tables from Go.
//
// Tables are opened read-only by default; WithWrite opens a table for
// writing. Open a table, inspect its contents, and release the underlying
// pxlib resources:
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
// The package provides Open and Close, the readers Count, Fields, Read,
// Rows and Metadata, and the writers Insert and Update (with WithWrite);
// each Row exposes Get.
// Text values are decoded with the code page from the table header or an
// explicit WithEncoding; field names can use a different page via
// WithFieldNameEncoding. External BLOB and Memo values are read from the
// table's .mb file, optionally selected by WithBlobFile.
//
// Update replaces a record in place when the table is opened with
// WithWrite. Delete validates its arguments, but in this release it
// returns ErrUnsupported; see their documentation.
//
// gopxlib is licensed under GPL-2.0-or-later. See LICENSE and NOTICE.
package gopxlib
