#ifndef GOPX_TABLE_H
#define GOPX_TABLE_H

#include <stdlib.h>

typedef struct gpx_table gpx_table;

/* A value copy of one Paradox field, allocated by gpx_table_fields. */
typedef struct gpx_field {
    char *name;
    unsigned char code;
    int size;
    int scale;
} gpx_field;

// Status codes reported by gpx_table_status().
#define GPX_OK 0
#define GPX_ERR_MISSING 1
#define GPX_ERR_UNREADABLE 2
#define GPX_ERR_OPEN_FAILED 3
#define GPX_ERR_TRUNCATED 4
#define GPX_ERR_ENCRYPTED_BLOB 5
#define GPX_ERR_NOT_WRITABLE 6
// Returned by gpx_field_alpha when the field holds a NUL byte before the
// end of the field and a non-NUL byte after it: a NUL embedded in the
// value by a foreign writer. *value stays NULL and nothing is allocated;
// gpx_table_message explains the reason.
#define GPX_ERR_ALPHA_NUL 7
// Returned by gpx_table_update when the record's AutoInc field is NULL:
// pxlib 0.6.10 px_convert_data treats a NULL AutoInc in an update as a
// request for the next counter value (it advances px_autoinc and stores
// the generated value), so the stored NULL and the header counter cannot
// be preserved. gpx_table_message explains the reason.
#define GPX_ERR_AUTOINC_NULL 8
// Returned by gpx_table_delete when the delete would leave the record's
// data block empty: pxlib 0.6.10 px_delete_data_from_block (pxb_px_head.c)
// stores addDataSize = -recordsize in that case, corrupting the block
// header so that the next read or insert of the block fails. The delete
// is rejected before touching the file.
#define GPX_ERR_LAST_RECORD_IN_BLOCK 9

// Returned by gpx_table_insert when pxlib accepted the record but the file
// could not be flushed or sized, or when pxlib reported an error during
// the insert (for example, the file-header write of put_px_head failed).
// The record stays pending in the pxlib cache until gpx_table_close
// writes it out; in the header-failure case pxlib does not rewrite the
// file header at close, so the record may not survive a reopen.
#define GPX_INSERT_NOT_PERSISTED (-2)

// Returned by gpx_table_update when pxlib accepted the record but the
// cached block or the stream could not be flushed to the file. The record
// was written into pxlib's cache; gpx_table_close makes one final checked
// attempt to write it out (see gpx_table_close).
#define GPX_UPDATE_NOT_PERSISTED (-3)

// Returned by gpx_table_delete when pxlib accepted the deletion (the
// record was removed from its block, the later records were shifted, and
// the file header was rewritten in pxlib's memory) but the cached block
// or the stream could not be flushed to the file. The change stays pending
// in pxlib's cache; gpx_table_close makes one final checked attempt to
// write it out (see gpx_table_close).
#define GPX_DELETE_NOT_PERSISTED (-4)

// gpx_table_open allocates the table. It returns NULL only when memory is
// unavailable; otherwise check gpx_table_status() before using the table.
gpx_table *gpx_table_open(const char *path);

/* Opens the table for reading and writing (stream mode rb+). A file the
 * OS refuses for writing reports GPX_ERR_NOT_WRITABLE. */
gpx_table *gpx_table_open_for_write(const char *path);

int gpx_table_status(const gpx_table *t);
const char *gpx_table_message(const gpx_table *t);
long gpx_table_num_records(const gpx_table *t);

/* Returns the code page (px_doscodepage) stored in the Paradox header,
 * or 0 when the table has no usable header value. */
int gpx_table_codepage(const gpx_table *t);

/* Returns the record size for a supported write header, zero for an
 * unsupported header and -1 for a missing document. */
int gpx_table_write_recordsize(const gpx_table *t);

/* A header snapshot owned by the caller. The tablename string is always
 * allocated (possibly empty); release it with gpx_header_meta_free. */
typedef struct gpx_header_meta {
    int formatversion;     // File format in tenths, e.g. 70 or 35
    int codepage;          // Header code page, 0 when absent
    unsigned char sortorder;
    int encrypted;         // 1 when the header has an encryption marker
    int autoinc;           // Raw header counter
    long numrecords;
    int numfields;
    char *tablename;       // Empty when the header has no name
} gpx_header_meta;

/* Copies the header snapshot into *out. Returns 0 on success and -1 when
 * the table or its header is unavailable; on failure *out is left zeroed
 * and nothing is allocated. */
int gpx_table_header_meta(const gpx_table *t, gpx_header_meta *out);

/* Releases the string owned by *h. A NULL pointer is a no-op. */
void gpx_header_meta_free(gpx_header_meta *h);

/* Copies the field metadata into a freshly allocated gpx_field array and
 * stores it in *out. Returns the field count (>= 0) or -1 on failure.
 * The array and all names belong to the caller: release them with
 * gpx_fields_free(arr, n). */
int gpx_table_fields(const gpx_table *t, gpx_field **out);

const gpx_field *gpx_fields_at(const gpx_field *f, int i);

void gpx_fields_free(gpx_field *f, int n);

/* Reads record recno into a freshly allocated buffer of the table's record
 * size and stores it in *buf. Returns 0 on success, GPX_ERR_TRUNCATED
 * if the record exceeds the file size, or -1 on other failures. The
 * buffer belongs to the caller: release it with gpx_record_free. */
int gpx_table_read_record(const gpx_table *t, int recno, char **buf);
void gpx_record_free(char *buf);

/* Decodes field fieldno of the record stored in buf. Each helper checks
 * the field's type, length and position against the table before touching
 * pxlib, so a mismatched field fails without a C call.
 *
 * gpx_field_long: *isnull is set to 1 for a NULL field, otherwise *value
 * receives the 32-bit value. Accepts Long, AutoInc, Date and Time fields;
 * all four are 4-byte integers decoded by PX_get_data_long (Date is a
 * serial day number, Time is whole milliseconds past midnight).
 * gpx_field_short: *isnull is set to 1 for a NULL field, otherwise *value
 * receives the 16-bit value.
 * gpx_field_byte: *isnull is set to 1 for a NULL field, otherwise *value
 * receives the decoded byte (0 for a false Logical, nonzero for true).
 * gpx_field_double: *isnull is set to 1 for a NULL field, otherwise *value
 * receives the double. Accepts Number, Currency and Timestamp fields; all
 * three are 8-byte IEEE-754 doubles decoded by PX_get_data_double (a
 * Timestamp stores oneBasedDay * 86400000 + millisecondsSinceMidnight).
 * gpx_field_bcd: copies the 17 raw bytes of a BCD field into the caller's
 * buffer (the Go side decodes the digits and scale).
 * gpx_field_bytes: copies the raw bytes of a Bytes field into the caller's
 * buffer; *len receives the number of bytes copied.
 * gpx_field_blob: copies the raw bytes of a plain MemoBLOb or BLOb
 * field (value prefix plus the trailing 10-byte descriptor) into the
 * caller's buffer. The field must be at least 10 bytes wide; the Go side
 * interprets the descriptor. Encrypted tables return GPX_ERR_ENCRYPTED_BLOB.
 * gpx_field_alpha: *value receives a heap copy without a length (free with
 * gpx_alpha_free), or NULL for a NULL field. Returns GPX_ERR_ALPHA_NUL
 * when the field holds a NUL before its end followed by a non-NUL byte
 * (a NUL embedded in the value); in that case *value stays NULL, nothing
 * is allocated, and gpx_table_message explains the reason.
 *
 * All return 0 on success and -1 when the field is missing, has another
 * type, or the record is too short. */
int gpx_field_long(const gpx_table *t, const char *buf, int fieldno, int *isnull, long *value);
int gpx_field_short(const gpx_table *t, const char *buf, int fieldno, int *isnull, short int *value);
int gpx_field_byte(const gpx_table *t, const char *buf, int fieldno, int *isnull, char *value);
int gpx_field_double(const gpx_table *t, const char *buf, int fieldno, int *isnull, double *value);
int gpx_field_bcd(const gpx_table *t, const char *buf, int fieldno, void *out17);
int gpx_field_bytes(const gpx_table *t, const char *buf, int fieldno, void *out, int cap, int *len);
int gpx_field_blob(const gpx_table *t, const char *buf, int fieldno, void *out, int cap);
int gpx_field_alpha(const gpx_table *t, const char *buf, int fieldno, char **value);

/* Releases an alpha string returned by gpx_field_alpha. A NULL pointer is
 * a no-op. */
void gpx_alpha_free(const gpx_table *t, char *v);

/* One input value for gpx_table_insert, in on-disk field order. The text
 * and bytes pointers must be C-owned (see gpx_in_alloc) and valid only
 * during the call; they must not point into Go memory. */
typedef struct gpx_in_value {
    int isnull;
    int kind;                    // GPX_IN_KIND_*, ignored when isnull
    long ival;                   // Short, Long, AutoInc, Date, Time, Logical
    double dval;                 // Number, Currency, Timestamp
    const unsigned char *text;   // encoded Alpha bytes, NUL-terminated
    int textlen;
    const unsigned char *bytes;  // Bytes payload, exact field width
    int byteslen;
} gpx_in_value;

/* Allocates a C-owned buffer of len bytes. The caller releases it with
 * gpx_in_free after the gpx_table_insert call that used it returns. */
unsigned char *gpx_in_alloc(int len);
void gpx_in_free(unsigned char *p);

#define GPX_IN_KIND_INT 1
#define GPX_IN_KIND_DOUBLE 2
#define GPX_IN_KIND_TEXT 3
#define GPX_IN_KIND_BYTES 4
// The field is not part of the update: gpx_table_update decodes it from
// the current record of the table, byte-exact where the format allows
// (raw copies for Alpha and Bytes). Only gpx_table_update may receive it.
#define GPX_IN_KIND_KEEP 5

/* Inserts one record covering every field of the table in on-disk order.
 * Returns the record number pxlib assigned (>= 0, not necessarily the
 * previous count) and refreshes the cached file size, or -1 when pxlib
 * rejected the record (gpx_table_message explains; gpx_table_status stays
 * GPX_OK). A return of GPX_INSERT_NOT_PERSISTED means the record was
 * inserted but persistence failed: the file could not be flushed or sized,
 * or pxlib reported an error during the insert (for example, the file
 * header write of put_px_head failed, which PX_insert_record ignores,
 * pxb_paradox.c:2215); gpx_table_message explains the reason. The record
 * stays pending in the pxlib cache until gpx_table_close; in the
 * header-failure case the header on disk is not rewritten at close and
 * the record may not survive a reopen. The pxval_t array and all value
 * copies are allocated and released by this function. */
int gpx_table_insert(const gpx_table *t, const gpx_in_value *vals, int n);

/* Replaces record recno in place, one value per field in on-disk order.
 * A GPX_IN_KIND_KEEP value is decoded from the record's current stored
 * bytes, so untouched fields keep their exact stored content. The record
 * is written back to its own position; the record count, the header and
 * all other records are not modified (pxlib does not rewrite the file
 * header for an update).
 *
 * Returns 0 on success, GPX_UPDATE_NOT_PERSISTED when the update is
 * accepted but could not be flushed to the file, GPX_ERR_ALPHA_NUL when
 * an Alpha field of the record holds a NUL with data after it (pxlib
 * would truncate it at the first NUL on the way to the file, losing
 * bytes), GPX_ERR_AUTOINC_NULL when the record's AutoInc field is NULL
 * (pxlib would replace it with a generated counter value and advance the
 * header counter), or -1 when pxlib rejected the update or the table has
 * a BCD field (gpx_table_message explains; gpx_table_status stays
 * GPX_OK).
 * The pxval_t array and all value copies are allocated and released by
 * this function. */
int gpx_table_update(const gpx_table *t, const gpx_in_value *vals, int n, int recno);

/* Deletes record recno: pxlib removes the record from its data block,
 * shifts the records after it to its position, and rewrites the file
 * header with the decremented record count (put_px_head, only when the
 * block step succeeded). The data block is never released, so the file
 * size does not change and the freed space stays usable for a later
 * insert.
 *
 * Returns 0 on success, GPX_DELETE_NOT_PERSISTED when the deletion was
 * accepted but could not be flushed to the file, GPX_ERR_LAST_RECORD_IN_BLOCK
 * when the deletion would leave the record's data block empty (pxlib 0.6.10
 * corrupts the block header in that case, so the delete is rejected
 * before the file is touched), or -1 when pxlib rejected the deletion
 * (for example, the record is out of range);
 * gpx_table_message explains the reason and gpx_table_status stays GPX_OK.
 * The deletion is not a transaction: if the block repack or the header
 * rewrite fails halfway, the file may be left in a mixed state, and a
 * repeat of the call on the same file is not promised. */
int gpx_table_delete(const gpx_table *t, int recno);

/* gpx_table_close releases exactly the resources allocated for t and makes
 * one final checked attempt to write out a pending record: a cached block
 * left dirty by a failed insert is written again, and fclose's flush is
 * checked. Returns 0 on success, or -1 when the pending data could not be
 * written to the file (gpx_table_message explains the reason). Call it
 * once per successful gpx_table_open, also for a table that failed to
 * open. */
int gpx_table_close(gpx_table *t);

void gpx_libversion(int *major, int *minor, int *patch);
#endif
