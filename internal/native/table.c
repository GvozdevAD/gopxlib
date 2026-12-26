#include "table.h"
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifdef GOPX_BUNDLED_PXLIB
// Bundled pxlib: the generated public header lives in this package.
#include <pxb_paradox.h>
#else
// External pxlib: the prepared public header is on the include path.
#include <paradox.h>
#endif

// The cached data block is written out by flush_inserted_block below,
// mirroring pxlib 0.6.10 px_flush (px_px_io.c). Calling px_flush across
// the module boundary does not work against the shared pxlib on Windows,
// where the internal symbol is not exported from px.dll.
#include <stdint.h>
#include <math.h>
#ifdef _WIN32
#include <io.h>
#include <windows.h>
#else
#include <sys/stat.h>
#include <unistd.h>
#endif

struct gpx_table {
    FILE *fp;    // PX_open_fp does not take ownership; we fclose it.
    pxdoc_t *doc; // one PX_delete per PX_new3, even when open fails.
    int64_t opened_size; // Size of this open file, not a second lookup by path.
    int status;   // GPX_OK once PX_open_fp succeeded.
    int open;     // 1 once open succeeded, so close releases the boot ref.
    int pxerrors; // non-warning pxlib errors since the last write-call reset
    char message[512]; // PX_new3 handler context; lives until gpx_table_close.
};

static FILE *open_path(const char *path, int write) {
#ifdef _WIN32
    int len = MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, path, -1, NULL, 0);
    if (!len) { errno = EINVAL; return NULL; }
    wchar_t *wide = calloc((size_t)len, sizeof(*wide));
    if (!wide) { errno = ENOMEM; return NULL; }
    FILE *fp = NULL;
    if (MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, path, -1, wide, len))
        fp = _wfopen(wide, write ? L"rb+" : L"rb");
    else
        errno = EINVAL;
    int saved = errno;
    free(wide);
    errno = saved;
    return fp;
#else
    return fopen(path, write ? "rb+" : "rb");
#endif
}

static int64_t opened_file_size(FILE *fp) {
#ifdef _WIN32
    return _filelengthi64(_fileno(fp));
#else
    struct stat st;
    return fstat(fileno(fp), &st) == 0 ? st.st_size : -1;
#endif
}

// pxlib 0.6.10 get_px_head checks for a negative read result. A file
// stream can instead return a positive short count. Check the same FILE
// before PX_boot and PX_open_fp. Keep record truncation checks in Read.
static const char *check_db_header(FILE *fp, int64_t file_size) {
    // On-disk TPxHeader and TPxDataHeader in pxlib's src/fileformat.h.
    enum { base_bytes = 0x58, data_bytes = 0x20, version_offset = 0x39 };
    unsigned char base[base_bytes];
    if (file_size < base_bytes)
        return "truncated Paradox base header";
    if (fread(base, 1, sizeof base, fp) != sizeof base)
        return "cannot read Paradox base header";

    const unsigned int declared = base[2] | ((unsigned int)base[3] << 8);
    const unsigned int version = base[version_offset];
    unsigned int minimum = base_bytes;
    // File version IDs 5 through 12 map to Paradox 4.0 through 7.0 in
    // this reader. Both indexed and non-indexed DBs have an extension.
    if ((base[4] == pxfFileTypIndexDB || base[4] == pxfFileTypNonIndexDB) &&
        version >= 5 && version <= 12)
        minimum += data_bytes;
    if (declared < minimum)
        return "declared Paradox header is too small";
    if (declared > file_size)
        return "declared Paradox header extends beyond end of file";
    if (fseek(fp, 0, SEEK_SET) != 0)
        return "cannot rewind Paradox header";
    return NULL;
}

// pxlib reports failures only through the error handler: pxdoc keeps no
// error state of its own (px_error, pxb_px_error.c). Record the first
// non-warning message of the current call and count its events; callers
// reset both through fresh_error_state before each pxlib call. Warnings
// are legitimate during a successful insert (pxb_paradox.c:2210) and must
// not turn a good insert into a failure.
static void capture(pxdoc_t *doc, int type, const char *msg, void *data) {
    (void)doc;
    gpx_table *t = (gpx_table *)data;
    if (type == PX_Warning)
        return;
    t->pxerrors++;
    if (!t->message[0])
        snprintf(t->message, sizeof(t->message), "%s", msg);
}

// Rule for the error state: any bridge entry whose failure reason the Go
// side may read back clears message and pxerrors before the pxlib call,
// so each failed call reports the reason pxlib logged for that call, not
// the first failure of the handle's life. Within one call the first
// non-warning message wins (the root cause: pxlib may log several
// messages for a single call). The const in the prototypes decorates the
// API only; the handle is ours to mutate.
static void fresh_error_state(gpx_table *t) {
    t->message[0] = '\0';
    t->pxerrors = 0;
}

// PX_boot and PX_shutdown are process-wide. The Go side serializes every
// pxlib call, so these plain counters need no lock of their own.
static int booted = 0;
static int open_docs = 0;

static void boot(void) {
    if (!booted) {
        PX_boot();
        booted = 1;
    }
}

static void release(void) {
    if (open_docs > 0)
        open_docs--;
    if (open_docs == 0 && booted) {
        PX_shutdown();
        booted = 0;
    }
}

static gpx_table *open_table(const char *path, int write) {
    gpx_table *t = calloc(1, sizeof *t);
    if (!t)
        return NULL;
    t->status = GPX_OK;

    FILE *fp = open_path(path, write);
    if (!fp) {
        if (errno == ENOENT)
            t->status = GPX_ERR_MISSING;
        else if (errno == EACCES || errno == EPERM)
            t->status = write ? GPX_ERR_NOT_WRITABLE : GPX_ERR_UNREADABLE;
        else
            t->status = GPX_ERR_UNREADABLE;
        return t;
    }
    t->fp = fp;
    t->opened_size = opened_file_size(fp);
    if (t->opened_size < 0) {
        t->status = GPX_ERR_OPEN_FAILED;
        snprintf(t->message, sizeof t->message, "cannot determine table size");
        return t; // The caller releases fp via gpx_table_close.
    }
    const char *header_error = check_db_header(fp, t->opened_size);
    if (header_error) {
        t->status = GPX_ERR_OPEN_FAILED;
        snprintf(t->message, sizeof t->message, "%s", header_error);
        return t; // gpx_table_close owns fp even if pxlib never started.
    }
    boot();

    t->doc = PX_new3(capture, NULL, NULL, NULL, t);
    if (t->doc && PX_open_fp(t->doc, fp) == 0) {
        t->open = 1;
        open_docs++;
        return t;
    }
    if (t->doc)
        PX_delete(t->doc); // PX_delete calls PX_close.
    t->doc = NULL;
    t->status = GPX_ERR_OPEN_FAILED;
    fclose(fp);
    t->fp = NULL;
    if (!t->message[0])
        snprintf(t->message, sizeof(t->message), "PX_open_fp failed");
    if (booted && open_docs == 0)
        release(); // roll back a failed first open
    return t;
}

gpx_table *gpx_table_open(const char *path) {
    return open_table(path, 0);
}

gpx_table *gpx_table_open_for_write(const char *path) {
    return open_table(path, 1);
}

int gpx_table_status(const gpx_table *t) {
    if (!t)
        return GPX_ERR_OPEN_FAILED;
    return t->status;
}

const char *gpx_table_message(const gpx_table *t) {
    if (!t)
        return "";
    return t->message;
}

long gpx_table_num_records(const gpx_table *t) {
    if (!t || !t->doc)
        return -1;
    fresh_error_state((gpx_table *)t);
    return (long)PX_get_num_records(t->doc);
}

int gpx_table_codepage(const gpx_table *t) {
    if (!t || !t->doc || !t->doc->px_head)
        return 0;
    return (int)t->doc->px_head->px_doscodepage;
}

int gpx_table_write_recordsize(const gpx_table *t) {
    if (!t || !t->doc || !t->doc->px_head)
        return -1;
    const pxhead_t *h = t->doc->px_head;
    if (h->px_filetype != pxfFileTypNonIndexDB || h->px_primarykeyfields != 0 ||
        h->px_writeprotected || h->px_encryption != 0 || h->px_numfields <= 0 ||
        h->px_recordsize <= 0)
        return 0;
    return h->px_recordsize;
}

int gpx_table_header_meta(const gpx_table *t, gpx_header_meta *out) {
    if (!out)
        return -1;
    memset(out, 0, sizeof *out);
    if (!t || !t->doc || !t->doc->px_head)
        return -1;
    pxdoc_t *d = t->doc;
    const pxhead_t *h = d->px_head;
    float version = 0.0f;
    if (PX_get_value(d, "fileversion", &version) != 0)
        return -1;
    // The tenths value (70, 35, ...) survives the float round trip exactly.
    out->formatversion = (int)lroundf(version * 10.0f);
    out->codepage = (int)h->px_doscodepage;
    // Unsigned read: the header member is a signed char, and codes 128-255
    // would otherwise follow the platform's char sign.
    out->sortorder = (unsigned char)h->px_sortorder;
    out->encrypted = h->px_encryption != 0;
    // Read as an integer: a float read loses precision past 2^24.
    out->autoinc = (int)h->px_autoinc;
    out->numrecords = (long)PX_get_num_records(d);
    out->numfields = PX_get_num_fields(d);
    if (out->numrecords < 0 || out->numfields < 0)
        return -1;
    char *name = NULL;
    if (PX_get_parameter(d, "tablename", &name) != 0)
        return -1;
    // The name pointer belongs to the document; copy it into the snapshot.
    out->tablename = strdup(name ? name : "");
    if (!out->tablename)
        return -1;
    return 0;
}

void gpx_header_meta_free(gpx_header_meta *h) {
    if (h && h->tablename)
        free(h->tablename);
}

int gpx_table_fields(const gpx_table *t, gpx_field **out) {
    if (!out)
        return -1;
    *out = NULL;
    if (!t || !t->doc)
        return -1;
    fresh_error_state((gpx_table *)t);
    int n = PX_get_num_fields(t->doc);
    if (n < 0) {
        *out = NULL;
        return -1;
    }
    gpx_field *arr = NULL;
    if (n > 0) {
        arr = calloc((size_t)n, sizeof *arr);
        if (!arr) {
            *out = NULL;
            return -1;
        }
    }
    for (int i = 0; i < n; i++) {
        pxfield_t *f = PX_get_field(t->doc, i);
        if (!f) {
            gpx_fields_free(arr, i);
            *out = NULL;
            return -1;
        }
        // px_fname is borrowed from the document; copy it into the snapshot.
        arr[i].name = f->px_fname ? strdup(f->px_fname) : strdup("");
        if (!arr[i].name) {
            gpx_fields_free(arr, i);
            *out = NULL;
            return -1;
        }
        arr[i].code = (unsigned char)f->px_ftype;
        arr[i].size = f->px_flen;
        arr[i].scale = f->px_fdc;
    }
    *out = arr;
    return n;
}

const gpx_field *gpx_fields_at(const gpx_field *f, int i) {
    if (!f || i < 0)
        return NULL;
    return f + i;
}

void gpx_fields_free(gpx_field *f, int n) {
    if (!f)
        return;
    for (int i = 0; i < n; i++)
        free(f[i].name);
    free(f);
}

int gpx_table_read_record(const gpx_table *t, int recno, char **buf) {
    if (!t || !t->doc || !buf)
        return -1;
    int rsz = PX_get_recordsize(t->doc);
    if (rsz <= 0)
        return -1;
    char *data = (char *)malloc((size_t)rsz);
    if (!data)
        return -1;
    int deleted = 0;
    pxdatablockinfo_t info = {0};
    fresh_error_state((gpx_table *)t);
    if (!PX_get_record2(t->doc, recno, data, &deleted, &info)) {
        free(data);
        return -1;
    }
    // pxlib zero-fills short block reads. Check the real record position
    // before decoding, allowing the last complete record to end at EOF.
    if (info.recordpos < 0 || info.recordpos > t->opened_size - rsz) {
        free(data);
        return GPX_ERR_TRUNCATED;
    }
    *buf = data;
    return 0;
}

void gpx_record_free(char *buf) {
    free(buf);
}

// Offsets of field fieldno within a record; -1 when the field is missing.
static int field_span(const gpx_table *t, int fieldno, int *off, int *len, int *ftype) {
    int n = PX_get_num_fields(t->doc);
    if (n <= 0 || fieldno < 0 || fieldno >= n)
        return -1;
    int o = 0;
    for (int i = 0; i < n; i++) {
        pxfield_t *f = PX_get_field(t->doc, i);
        if (!f || f->px_flen < 0)
            return -1;
        if (i == fieldno) {
            *off = o;
            *len = f->px_flen;
            *ftype = f->px_ftype;
            return 0;
        }
        o += f->px_flen;
    }
    return -1;
}

int gpx_field_long(const gpx_table *t, const char *buf, int fieldno, int *isnull, long *value) {
    int off, len, ftype;
    if (!t || !t->doc || !buf || !isnull || !value)
        return -1;
    if (field_span(t, fieldno, &off, &len, &ftype) < 0)
        return -1;
    // Long, AutoInc, Date and Time are all 4-byte integers decoded by
    // PX_get_data_long; only the Paradox type code differs.
    if ((ftype != pxfLong && ftype != pxfAutoInc && ftype != pxfDate &&
         ftype != pxfTime) ||
        len != 4 || off + 4 > PX_get_recordsize(t->doc))
        return -1;
    long v = 0;
    int r = PX_get_data_long(t->doc, (char *)buf + off, len, &v);
    if (r == 0) {
        *isnull = 1;
        *value = 0;
        return 0;
    }
    if (r < 0)
        return -1;
    *isnull = 0;
    *value = v;
    return 0;
}

int gpx_field_short(const gpx_table *t, const char *buf, int fieldno, int *isnull, short int *value) {
    int off, len, ftype;
    if (!t || !t->doc || !buf || !isnull || !value)
        return -1;
    if (field_span(t, fieldno, &off, &len, &ftype) < 0)
        return -1;
    if (ftype != pxfShort || len != 2 || off + 2 > PX_get_recordsize(t->doc))
        return -1;
    short int v = 0;
    int r = PX_get_data_short(t->doc, (char *)buf + off, len, &v);
    if (r == 0) {
        *isnull = 1;
        *value = 0;
        return 0;
    }
    if (r < 0)
        return -1;
    *isnull = 0;
    *value = v;
    return 0;
}

int gpx_field_byte(const gpx_table *t, const char *buf, int fieldno, int *isnull, char *value) {
    int off, len, ftype;
    if (!t || !t->doc || !buf || !isnull || !value)
        return -1;
    if (field_span(t, fieldno, &off, &len, &ftype) < 0)
        return -1;
    if (ftype != pxfLogical || len != 1 || off + 1 > PX_get_recordsize(t->doc))
        return -1;
    char v = 0;
    int r = PX_get_data_byte(t->doc, (char *)buf + off, len, &v);
    if (r == 0) {
        *isnull = 1;
        *value = 0;
        return 0;
    }
    if (r < 0)
        return -1;
    *isnull = 0;
    *value = v;
    return 0;
}

int gpx_field_double(const gpx_table *t, const char *buf, int fieldno, int *isnull, double *value) {
    int off, len, ftype;
    if (!t || !t->doc || !buf || !isnull || !value)
        return -1;
    if (field_span(t, fieldno, &off, &len, &ftype) < 0)
        return -1;
    // Number, Currency and Timestamp are all 8-byte IEEE-754 doubles read
    // by PX_get_data_double; only the Paradox type code differs.
    if ((ftype != pxfNumber && ftype != pxfCurrency && ftype != pxfTimestamp) ||
        len != 8 || off + 8 > PX_get_recordsize(t->doc))
        return -1;
    double v = 0;
    int r = PX_get_data_double(t->doc, (char *)buf + off, len, &v);
    if (r == 0) {
        *isnull = 1;
        *value = 0;
        return 0;
    }
    if (r < 0)
        return -1;
    *isnull = 0;
    *value = v;
    return 0;
}

int gpx_field_bcd(const gpx_table *t, const char *buf, int fieldno, void *out17) {
    int off, len, ftype;
    if (!t || !t->doc || !buf || !out17)
        return -1;
    if (field_span(t, fieldno, &off, &len, &ftype) < 0)
        return -1;
    // BCD is a fixed 17-byte field. Copy the raw bytes; the Go side decodes
    // the sign, scale, and 32 packed decimal digits without any locale.
    if (ftype != pxfBCD || len != 17 || off + 17 > PX_get_recordsize(t->doc))
        return -1;
    memcpy(out17, buf + off, 17);
    return 0;
}

int gpx_field_bytes(const gpx_table *t, const char *buf, int fieldno, void *out, int cap, int *len) {
    int off, flen, ftype;
    if (!t || !t->doc || !buf || !out || cap <= 0)
        return -1;
    if (field_span(t, fieldno, &off, &flen, &ftype) < 0)
        return -1;
    // Bytes is fixed-width binary. Return the whole field, even when it is
    // all zeros; Paradox does not reliably distinguish a binary NULL here.
    if (ftype != pxfBytes || flen <= 0 || flen > cap || off + flen > PX_get_recordsize(t->doc))
        return -1;
    memcpy(out, buf + off, (size_t)flen);
    if (len)
        *len = flen;
    return 0;
}

int gpx_field_blob(const gpx_table *t, const char *buf, int fieldno, void *out, int cap) {
    int off, flen, ftype;
    if (!t || !t->doc || !buf || !out || cap <= 0)
        return -1;
    if (field_span(t, fieldno, &off, &flen, &ftype) < 0)
        return -1;
    if (!t->doc->px_head)
        return -1;
    // The external reader only supports plain MB files.
    if (t->doc->px_head->px_encryption != 0)
        return GPX_ERR_ENCRYPTED_BLOB;
    // MemoBLOb and BLOb store a 10-byte descriptor at the end
    // of the field (32-bit offset, 32-bit size, 16-bit modification number).
    // Reject narrower fields and wrong types before copying; the Go side
    // interprets the descriptor.
    if ((ftype != pxfMemoBLOb && ftype != pxfBLOb) ||
        flen < 10 || flen > cap || off + flen > PX_get_recordsize(t->doc))
        return -1;
    memcpy(out, buf + off, (size_t)flen);
    return 0;
}

int gpx_field_alpha(const gpx_table *t, const char *buf, int fieldno, char **value) {
    int off, len, ftype;
    if (!t || !t->doc || !buf || !value)
        return -1;
    if (field_span(t, fieldno, &off, &len, &ftype) < 0)
        return -1;
    if (ftype != pxfAlpha || len <= 0 || off + len > PX_get_recordsize(t->doc))
        return -1;
    char *v;
    int r = PX_get_data_alpha(t->doc, (char *)buf + off, len, &v);
    if (r == 0) {
        *value = NULL;
        return 0;
    }
    *value = NULL;
    if (r < 0)
        return -1;
    // NUL padding is NULs. A non-NUL byte after the first NUL means a
    // foreign writer embedded a NUL inside the value; returning the
    // prefix would silently drop data, so report it. Scan the raw record
    // bytes, not the pxlib copy: pxlib builds with iconv/recode stop at
    // the first NUL themselves, and the raw bytes are identical in every
    // link mode. A full-width field without a NUL is a valid value.
    gpx_table *tt = (gpx_table *)t; // the const in the prototype decorates the API only
    {
        const char *d = buf + off;
        for (int p = 0; p < len; p++) {
            if (d[p] != '\0')
                continue;
            for (int q = p + 1; q < len; q++) {
                if (d[q] != '\0') {
                    tt->doc->free(tt->doc, v);
                    snprintf(tt->message, sizeof tt->message,
                             "alpha field %d holds a NUL at byte %d with data after it; the value after the NUL cannot be recovered",
                             fieldno, p);
                    return GPX_ERR_ALPHA_NUL;
                }
            }
            break; // NUL padding from the first NUL on: the value is [0, p)
        }
    }
    *value = v;
    return 0;
}

// gpx_alpha_free releases a string returned by gpx_field_alpha. The string
// is allocated by the pxlib document, so it must be released with the
// document's own free function. Passing NULL is a no-op.
void gpx_alpha_free(const gpx_table *t, char *v) {
    if (t && t->doc && v) {
        t->doc->free(t->doc, v);
    }
}

// Writes the cached data block to the file, mirroring pxlib 0.6.10
// px_flush (px_px_io.c) for the non-encrypted layout. The write gate
// keeps px_encryption at zero, so pxlib's encryption branch cannot apply
// to a table opened for writing. pxlib's own PX_close still runs its
// px_flush, which is a no-op once the block is written out.
static int flush_inserted_block(gpx_table *t) {
    pxdoc_t *doc = t->doc;
    if (!doc->curblockdirty || doc->curblock == NULL || doc->curblocknr < 1)
        return 0;
    const pxhead_t *h = doc->px_head;
    long blocksize = (long)h->px_maxtablesize * 0x400;
    long pos = (long)h->px_headersize + (doc->curblocknr - 1) * blocksize;
    if (fseek(t->fp, pos, SEEK_SET) != 0)
        return -1;
    if (fwrite(doc->curblock, 1, (size_t)blocksize, t->fp) != (size_t)blocksize)
        return -1;
    doc->curblockdirty = 0;
    return 0;
}

// Builds the pxval_t array pxlib expects from the gpx_in_value list.
// record is the raw stored bytes of the record being updated (non-NULL
// for gpx_table_update, NULL for gpx_table_insert): a GPX_IN_KIND_KEEP
// value is decoded from it, and record may not be NULL then. Every
// pxval_t and every raw copy for a KEEP field is allocated with the
// document's own allocator and released by free_pxvals. The text and
// bytes payloads of non-KEEP values point into C buffers owned by the
// caller, which must outlive the pxlib call that uses the array.
static int build_pxvals(gpx_table *t, const gpx_in_value *vals, int n,
                        const char *record, int *alphaNul, int *autoincNull,
                        pxval_t ***out, unsigned char ***outOwned) {
    pxdoc_t *doc = t->doc;
    if (alphaNul)
        *alphaNul = 0;
    if (autoincNull)
        *autoincNull = 0;
    pxval_t **arr = (pxval_t **)doc->malloc(doc, (size_t)n * sizeof *arr,
                                            "Allocate memory for value array");
    if (!arr)
        return -1;
    unsigned char **owned = (unsigned char **)calloc((size_t)n, sizeof *owned);
    if (!owned) {
        doc->free(doc, arr);
        return -1;
    }
    for (int i = 0; i < n; i++) {
        pxval_t *v = (pxval_t *)doc->malloc(doc, sizeof *v, "Allocate memory for pxval_t");
        if (!v) {
            for (int j = 0; j <= i; j++)
                doc->free(doc, arr[j]);
            doc->free(doc, arr);
            free(owned);
            return -1;
        }
        memset(v, 0, sizeof *v);
        arr[i] = v;
        const gpx_in_value *in = &vals[i];
        pxfield_t *f = PX_get_field(doc, i);
        int ok = 0;
        if (in->isnull) {
            if (f && f->px_ftype == pxfAutoInc) {
                // px_convert_data (pxb_paradox.c) treats a NULL AutoInc
                // as a request for the next counter value: it advances
                // px_autoinc and stores the generated value. Neither the
                // requested NULL nor the header counter can be preserved,
                // so report the cause instead of corrupting both.
                if (autoincNull)
                    *autoincNull = 1;
                snprintf(t->message, sizeof t->message,
                         "field %d is an AutoInc field with a NULL value; pxlib would replace it with a generated counter value",
                         i);
                ok = 0;
            } else {
                v->isnull = 1;
                ok = f != NULL;
            }
        } else if (in->kind == GPX_IN_KIND_KEEP) {
            // The record bytes are the source of truth for untouched
            // fields: integers and doubles are decoded and re-encoded
            // byte-exactly by pxlib's PX_put_data_* (sign bit and zero
            // encoding round-trip, NULL stays all zeros), Alpha and Bytes
            // are copied raw. PX_put_data_alpha stops at the first NUL
            // (px_convert_data, strlen), so a NUL with data after it
            // would lose bytes: report it instead of writing a corrupted
            // field. A NUL from the first byte on is padding, which the
            // zeroed record buffer reproduces.
            if (!f || !record) {
                ok = 0;
            } else {
                // Success is the default below; each failure path sets
                // ok = 0.
                ok = 1;
                int off = 0;
                for (int j = 0; j < i && off >= 0; j++) {
                    pxfield_t *gj = PX_get_field(doc, j);
                    if (!gj || gj->px_flen < 0)
                        off = -1;
                    else
                        off += gj->px_flen;
                }
                if (off < 0 || off + f->px_flen > PX_get_recordsize(doc)) {
                    ok = 0;
                } else {
                    const char *d = record + off;
                    switch (f->px_ftype) {
                    case pxfShort: {
                        short int x = 0;
                        int r = PX_get_data_short(doc, (char *)d, f->px_flen, &x);
                        if (r == 0) {
                            v->isnull = 1;
                        } else if (r > 0) {
                            v->value.lval = (long)x;
                        } else {
                            ok = 0;
                        }
                        break;
                    }
                    case pxfLong:
                    case pxfAutoInc:
                    case pxfDate:
                    case pxfTime: {
                        long x = 0;
                        int r = PX_get_data_long(doc, (char *)d, f->px_flen, &x);
                        if (r == 0 && f->px_ftype == pxfAutoInc) {
                            // px_convert_data (pxb_paradox.c) treats a NULL
                            // AutoInc in an update as a request for the next
                            // counter value: it advances px_autoinc and
                            // stores the generated value. Neither the stored
                            // NULL nor the header counter can be preserved,
                            // so reject instead of corrupting both.
                            if (autoincNull)
                                *autoincNull = 1;
                            snprintf(t->message, sizeof t->message,
                                     "field %d is a NULL AutoInc field; pxlib would replace it with a generated counter value",
                                     i);
                            ok = 0;
                        } else if (r == 0) {
                            v->isnull = 1;
                        } else if (r > 0) {
                            v->value.lval = x;
                        } else {
                            ok = 0;
                        }
                        break;
                    }
                    case pxfLogical: {
                        char x = 0;
                        int r = PX_get_data_byte(doc, (char *)d, f->px_flen, &x);
                        if (r == 0) {
                            v->isnull = 1;
                        } else if (r > 0) {
                            v->value.lval = (long)x;
                        } else {
                            ok = 0;
                        }
                        break;
                    }
                    case pxfNumber:
                    case pxfCurrency:
                    case pxfTimestamp: {
                        double x = 0.0;
                        int r = PX_get_data_double(doc, (char *)d, f->px_flen, &x);
                        if (r == 0) {
                            v->isnull = 1;
                        } else if (r > 0) {
                            v->value.dval = x;
                        } else {
                            ok = 0;
                        }
                        break;
                    }
                    case pxfAlpha: {
                        int embedded = 0;
                        for (int p = 0; p < f->px_flen && !embedded; p++) {
                            if (d[p] != '\0')
                                continue;
                            for (int q = p + 1; q < f->px_flen; q++) {
                                if (d[q] != '\0') {
                                    embedded = 1;
                                    break;
                                }
                            }
                        }
                        if (embedded) {
                            if (alphaNul)
                                *alphaNul = 1;
                            snprintf(t->message, sizeof t->message,
                                     "alpha field %d holds a NUL with data after it; pxlib would lose the bytes after the NUL",
                                     i);
                            ok = 0;
                        } else {
                            unsigned char *copy = (unsigned char *)doc->malloc(
                                doc, (size_t)f->px_flen, "Allocate memory for the untouched alpha field");
                            if (!copy) {
                                ok = 0;
                            } else {
                                memcpy(copy, d, (size_t)f->px_flen);
                                v->value.str.val = (char *)copy;
                                v->value.str.len = f->px_flen;
                                owned[i] = copy;
                            }
                        }
                        break;
                    }
                    case pxfBytes: {
                        int allzero = 1;
                        for (int p = 0; p < f->px_flen; p++) {
                            if (d[p] != '\0') {
                                allzero = 0;
                                break;
                            }
                        }
                        if (allzero) {
                            v->isnull = 1; // the zeroed record buffer reproduces the bytes
                        } else {
                            unsigned char *copy = (unsigned char *)doc->malloc(
                                doc, (size_t)f->px_flen, "Allocate memory for the untouched bytes field");
                            if (!copy) {
                                ok = 0;
                            } else {
                                memcpy(copy, d, (size_t)f->px_flen);
                                v->value.str.val = (char *)copy;
                                v->value.str.len = f->px_flen;
                                owned[i] = copy;
                            }
                        }
                        break;
                    }
                    default:
                        // BCD is rejected by gpx_table_update before this
                        // point; BLOB and Memo are rejected at open.
                        ok = 0;
                        break;
                    }
                }
            }
        } else {
            // textlen/byteslen are int lengths set from Go len() by the
            // public bridge, so they are never negative; the guards below
            // are defensive for direct C callers and do not gate the Go API.
            switch (in->kind) {
            case GPX_IN_KIND_INT:
                if (f && (f->px_ftype == pxfShort || f->px_ftype == pxfLong ||
                          f->px_ftype == pxfAutoInc || f->px_ftype == pxfDate ||
                          f->px_ftype == pxfTime || f->px_ftype == pxfLogical)) {
                    v->value.lval = in->ival;
                    ok = 1;
                }
                break;
            case GPX_IN_KIND_DOUBLE:
                if (f && (f->px_ftype == pxfNumber || f->px_ftype == pxfCurrency ||
                          f->px_ftype == pxfTimestamp)) {
                    v->value.dval = in->dval;
                    ok = 1;
                }
                break;
            case GPX_IN_KIND_TEXT:
                // The payload is C-owned and NUL-terminated; pxlib copies it
                // into the record during PX_insert_record / PX_update_record.
                if (f && f->px_ftype == pxfAlpha && in->text && in->textlen >= 0) {
                    v->value.str.val = (char *)in->text;
                    v->value.str.len = in->textlen;
                    ok = 1;
                }
                break;
            case GPX_IN_KIND_BYTES:
                if (f && f->px_ftype == pxfBytes && in->bytes && in->byteslen > 0) {
                    v->value.str.val = (char *)in->bytes;
                    v->value.str.len = in->byteslen;
                    ok = 1;
                }
                break;
            default:
                break;
            }
        }
        if (!ok) {
            for (int j = 0; j <= i; j++) {
                if (owned[j])
                    doc->free(doc, owned[j]);
                doc->free(doc, arr[j]);
            }
            doc->free(doc, arr);
            free(owned);
            return -1;
        }
    }
    *out = arr;
    *outOwned = owned;
    return 0;
}

// Releases the array and the KEEP-field raw copies allocated by
// build_pxvals. Call it exactly once for a successful build; a failed
// build releases its own allocations.
static void free_pxvals(pxdoc_t *doc, pxval_t **arr, unsigned char *owned[], int n) {
    if (!arr)
        return;
    for (int i = 0; i < n; i++) {
        if (owned && owned[i])
            doc->free(doc, owned[i]);
        doc->free(doc, arr[i]);
    }
    doc->free(doc, arr);
    if (owned)
        free(owned);
}

int gpx_table_insert(const gpx_table *t, const gpx_in_value *vals, int n) {
    if (!t || !t->doc || !t->doc->px_head || !vals || n <= 0)
        return -1;
    pxdoc_t *doc = t->doc;
    pxhead_t *h = doc->px_head;
    // Writing is only supported for the verified non-indexed layout.
    if (gpx_table_write_recordsize(t) <= 0)
        return -1;
    int numfields = h->px_numfields;
    if (numfields != n)
        return -1;

    pxval_t **arr = NULL;
    unsigned char **owned = NULL;
    if (build_pxvals((gpx_table *)t, vals, n, NULL, NULL, NULL, &arr, &owned) < 0)
        return -1;

    // PX_insert_record ignores the result of put_px_head
    // (pxb_paradox.c:2215), so the insert's failure is only visible
    // through the handler: the reset brackets the call together with the
    // pxerrors check below.
    gpx_table *tt = (gpx_table *)t;
    fresh_error_state(tt);
    int recno = PX_insert_record(doc, arr);
    free_pxvals(doc, arr, owned, numfields);

    if (recno >= 0) {
        // A failed file-header write (or any other pxlib failure) arrives
        // here as recno >= 0 plus a recorded error. Report a persistence
        // failure instead of a false success: the pxlib reason is in
        // t->message, and neither the data block nor opened_size is
        // refreshed. The record's data stays in the pxlib cache; pxlib
        // does not rewrite the file header at close, so the record may
        // not survive a reopen.
        if (tt->pxerrors > 0) {
            if (!tt->message[0])
                snprintf(tt->message, sizeof tt->message,
                         "pxlib reported an error during the insert");
            return GPX_INSERT_NOT_PERSISTED;
        }
        // pxlib keeps the last data block in a one-block memory cache and
        // reaches the file only through it: px_write is the only place that
        // marks the cache dirty (px_px_io.c), a block is loaded from the
        // file before it is touched in a cold cache, and pxlib's flows
        // fully initialize a new block (header plus body) before any
        // partial write. The cached block therefore always holds the
        // freshly written record. Publishing it is required, not optional:
        // PX_insert_record leaves the record in the cache until a flush or
        // PX_close.
        if (flush_inserted_block(tt) != 0) {
            snprintf(tt->message, sizeof tt->message,
                     "record %d was inserted, but writing the cached block to the file failed (errno %d)",
                     recno, errno);
            return GPX_INSERT_NOT_PERSISTED;
        }
        // The block write still sits in the stdio buffer, which fstat
        // cannot see; flush this table's own stream first. The record
        // stays pending in the pxlib cache until Close.
        if (fflush(t->fp) != 0) {
            snprintf(tt->message, sizeof tt->message,
                     "record %d was inserted, but flushing the file failed (errno %d)",
                     recno, errno);
            return GPX_INSERT_NOT_PERSISTED;
        }
        // The read path caps record positions by the size captured at
        // open, so refresh it. A failed fstat cannot confirm that the
        // record reached the file, so report the failure.
        int64_t sz = opened_file_size(t->fp);
        if (sz < 0) {
            snprintf(tt->message, sizeof tt->message,
                     "record %d was inserted, but the file size could not be determined", recno);
            return GPX_INSERT_NOT_PERSISTED;
        }
        tt->opened_size = sz;
    }
    return recno;
}

int gpx_table_update(const gpx_table *t, const gpx_in_value *vals, int n, int recno) {
    if (!t || !t->doc || !t->doc->px_head || !vals || n <= 0)
        return -1;
    pxdoc_t *doc = t->doc;
    const pxhead_t *h = doc->px_head;
    // Writing is only supported for the verified non-indexed layout.
    if (gpx_table_write_recordsize(t) <= 0)
        return -1;
    int numfields = h->px_numfields;
    if (numfields != n)
        return -1;
    if (recno < 0 || recno >= h->px_numrecords) {
        snprintf(((gpx_table *)t)->message, sizeof(((gpx_table *)t)->message),
                 "record %d is out of range (%d records)", recno, h->px_numrecords);
        return -1;
    }
    // pxlib 0.6.10 px_convert_data writes a BCD field through
    // PX_put_data_bcd with the field width (17) where the number of
    // decimal digits is expected, so the stored scale is always
    // corrupted. Reject the whole table before touching the file; the Go
    // side applies the same gate, this guards a direct C call.
    for (int i = 0; i < numfields; i++) {
        pxfield_t *f = PX_get_field(doc, i);
        if (f && f->px_ftype == pxfBCD) {
            snprintf(((gpx_table *)t)->message, sizeof(((gpx_table *)t)->message),
                     "table has a BCD field (%d), which is not supported for update", i);
            return -1;
        }
    }
    // Read the record's current bytes: the read-modify-write baseline for
    // every KEEP value. PX_update_record rebuilds the whole record from
    // the value array, so every field needs an explicit value.
    int rsz = PX_get_recordsize(doc);
    if (rsz <= 0)
        return -1;
    char *record = (char *)malloc((size_t)rsz);
    if (!record)
        return -1;
    int deleted = 0;
    pxdatablockinfo_t info = {0};
    gpx_table *tt = (gpx_table *)t;
    fresh_error_state(tt);
    if (!PX_get_record2(doc, recno, record, &deleted, &info) ||
        info.recordpos < 0 || info.recordpos > tt->opened_size - rsz) {
        if (!tt->message[0])
            snprintf(tt->message, sizeof tt->message, "could not read record %d for the update", recno);
        free(record);
        return -1;
    }
    pxval_t **arr = NULL;
    unsigned char **owned = NULL;
    int alphaNul = 0;
    int autoincNull = 0;
    if (build_pxvals(tt, vals, n, record, &alphaNul, &autoincNull, &arr, &owned) < 0) {
        if (!tt->message[0])
            snprintf(tt->message, sizeof tt->message, "could not build the update value for some field");
        free_pxvals(doc, arr, owned, numfields);
        free(record);
        if (alphaNul)
            return GPX_ERR_ALPHA_NUL;
        if (autoincNull)
            return GPX_ERR_AUTOINC_NULL;
        return -1;
    }
    free(record);
    // PX_update_record reports a failure only through the error handler
    // (px_error); a non-negative return is the position in the block and
    // is not a status, so the pxerrors count is the success signal.
    fresh_error_state(tt);
    int ret = PX_update_record(doc, arr, recno);
    free_pxvals(doc, arr, owned, numfields);
    if (ret < 0) {
        if (!tt->message[0])
            snprintf(tt->message, sizeof tt->message, "pxlib rejected the update of record %d", recno);
        return -1;
    }
    if (tt->pxerrors > 0) {
        // A pxlib failure during the update arrives here with a non-
        // negative return. Report a persistence failure instead of a
        // false success; the pxlib reason is in t->message.
        if (!tt->message[0])
            snprintf(tt->message, sizeof tt->message, "pxlib reported an error during the update");
        return GPX_UPDATE_NOT_PERSISTED;
    }
    // pxlib keeps the last data block in a one-block memory cache and
    // reaches the file only through it: the updated record sits in the
    // cache until a flush. Publishing it is required, not optional:
    // PX_update_record leaves it there until a flush or PX_close (the
    // insert carries the same requirement).
    if (flush_inserted_block(tt) != 0) {
        snprintf(tt->message, sizeof tt->message,
                 "record %d was updated, but writing the cached block to the file failed (errno %d)",
                 recno, errno);
        return GPX_UPDATE_NOT_PERSISTED;
    }
    // The block write still sits in the stdio buffer, which an
    // independent reader cannot see; flush this table's own stream first.
    if (fflush(tt->fp) != 0) {
        snprintf(tt->message, sizeof tt->message,
                 "record %d was updated, but flushing the file failed (errno %d)",
                 recno, errno);
        return GPX_UPDATE_NOT_PERSISTED;
    }
    // No fstat here: an update does not change the file size, so the
    // opened_size captured at open stays valid for the read path.
    return 0;
}

int gpx_table_delete(const gpx_table *t, int recno) {
    if (!t || !t->doc || !t->doc->px_head)
        return -1;
    const pxhead_t *h = t->doc->px_head;
    // Writing is only supported for the verified non-indexed layout.
    if (gpx_table_write_recordsize(t) <= 0)
        return -1;
    if (recno < 0 || recno >= h->px_numrecords) {
        snprintf(((gpx_table *)t)->message, sizeof(((gpx_table *)t)->message),
                 "record %d is out of range (%d records)", recno, h->px_numrecords);
        return -1;
    }
    // pxlib 0.6.10 defect, found by the single-record acceptance case:
    // px_delete_data_from_block (pxb_px_head.c) decrements the block's
    // record count before multiplying it into addDataSize, so deleting
    // the only record of a block stores addDataSize = -recordsize
    // (0xFFFC). PX_delete_record (pxb_paradox.c:2395) treats the returned
    // remaining count of 0 as success (ret >= 0) and rewrites the file
    // header, leaving the block header corrupt: the next read or insert
    // of that block fails ("...stored in index (0) is unequal to ... block
    // header (16384)"). Reject before the file is touched.
    {
        // TDataBlock is pxlib's private 6-byte data-block header
        // (nextBlock + prevBlock + addDataSize, pxb_fileformat.h); the
        // capacity formula is the one pxlib itself uses
        // (px_delete_data_from_block, px_find_slot).
        long cap = ((long)h->px_maxtablesize * 0x400 - 6) / h->px_recordsize;
        if (cap <= 0) {
            snprintf(((gpx_table *)t)->message, sizeof(((gpx_table *)t)->message),
                     "the table layout does not hold records");
            return -1;
        }
        long blockfirst = (long)(recno / cap) * cap;
        long blocklast = blockfirst + cap;
        if (h->px_numrecords < blocklast)
            blocklast = h->px_numrecords;
        if (blocklast - blockfirst <= 1) {
            snprintf(((gpx_table *)t)->message, sizeof(((gpx_table *)t)->message),
                     "deleting the only record of its data block corrupts the block header in pxlib 0.6.10 (addDataSize = -recordsize), so it is rejected");
            return GPX_ERR_LAST_RECORD_IN_BLOCK;
        }
    }
    // PX_delete_record reports a failure only through the error handler
    // (px_error) and returns the remaining record count of the block
    // (>= 1) on success: px_delete_data_from_block removes the record,
    // shifts the later records of the block over it, and rewrites the
    // block header; only then are px_numrecords decremented and the file
    // header rewritten with one put_px_head call (pxb_paradox.c:2395).
    // No value is re-encoded, so a BCD table is a valid delete target
    // (unlike gpx_table_update, there is no BCD gate here).
    gpx_table *tt = (gpx_table *)t;
    fresh_error_state(tt);
    int ret = PX_delete_record(t->doc, recno);
    if (ret < 0) {
        if (!tt->message[0])
            snprintf(tt->message, sizeof tt->message, "pxlib rejected the delete of record %d", recno);
        return -1;
    }
    if (tt->pxerrors > 0) {
        // A pxlib failure during the delete (for example, the file-header
        // write of put_px_head, which PX_delete_record does not check)
        // arrives here with a non-negative return. Report a persistence
        // failure instead of a false success; the pxlib reason is in
        // t->message, and the file may be left in a mixed state.
        if (!tt->message[0])
            snprintf(tt->message, sizeof tt->message, "pxlib reported an error during the delete");
        return GPX_DELETE_NOT_PERSISTED;
    }
    // pxlib keeps the last data block in a one-block memory cache and
    // reaches the file only through it: the repacked block and the
    // rewritten file header sit in the cache until a flush (the insert
    // and the update carry the same requirement).
    if (flush_inserted_block(tt) != 0) {
        snprintf(tt->message, sizeof tt->message,
                 "record %d was deleted, but writing the cached block to the file failed (errno %d)",
                 recno, errno);
        return GPX_DELETE_NOT_PERSISTED;
    }
    // The block write still sits in the stdio buffer, which an
    // independent reader cannot see; flush this table's own stream first.
    if (fflush(tt->fp) != 0) {
        snprintf(tt->message, sizeof tt->message,
                 "record %d was deleted, but flushing the file failed (errno %d)",
                 recno, errno);
        return GPX_DELETE_NOT_PERSISTED;
    }
    // No fstat here: a delete does not change the file size (pxlib never
    // releases the data block), so the opened_size captured at open stays
    // valid for the read path.
    return 0;
}

unsigned char *gpx_in_alloc(int len) {
    if (len < 0)
        return NULL;
    return (unsigned char *)malloc((size_t)len);
}

void gpx_in_free(unsigned char *p) {
    free(p);
}

int gpx_table_close(gpx_table *t) {
    if (!t)
        return 0;
    int rc = 0;
    if (t->doc && t->fp) {
        // Final checked attempt for a record left pending by a failed
        // insert. A dirty cached block (block write failed in the insert)
        // is written out again here; a stream already in error state
        // (fflush failed after the block was written) is caught by the
        // checked fclose below. pxlib's PX_close runs px_flush as well,
        // but it reports nothing, so the checked paths are these two.
        if (t->doc->curblockdirty && flush_inserted_block(t) != 0) {
            rc = -1;
            snprintf(t->message, sizeof t->message,
                     "closing the table: writing the cached block to the file failed (errno %d)",
                     errno);
        }
    }
    if (t->doc) {
        PX_delete(t->doc);
        t->doc = NULL;
    }
    if (t->fp) {
        // fclose performs the last fflush of the stream: a pending record
        // reaches the file only if it succeeds.
        if (fclose(t->fp) != 0 && rc == 0) {
            rc = -1;
            snprintf(t->message, sizeof t->message,
                     "closing the table: the pending record could not be written to the file (errno %d)",
                     errno);
        }
        t->fp = NULL;
    }
    if (t->open)
        release();
    free(t);
    return rc;
}

void gpx_libversion(int *major, int *minor, int *patch) {
    *major = PX_get_majorversion();
    *minor = PX_get_minorversion();
    *patch = PX_get_subminorversion();
}
