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

    pxval_t **arr = (pxval_t **)doc->malloc(doc, (size_t)numfields * sizeof *arr,
                                            "Allocate memory for insert value array");
    if (!arr)
        return -1;
    for (int i = 0; i < numfields; i++) {
        pxval_t *v = (pxval_t *)doc->malloc(doc, sizeof *v, "Allocate memory for pxval_t");
        if (!v) {
            for (int j = 0; j <= i; j++)
                doc->free(doc, arr[j]);
            doc->free(doc, arr);
            return -1;
        }
        memset(v, 0, sizeof *v);
        arr[i] = v;
        const gpx_in_value *in = &vals[i];
        if (in->isnull) {
            v->isnull = 1;
            continue;
        }
        pxfield_t *f = PX_get_field(doc, i);
        int ok = 0;
        // textlen/byteslen are int lengths set from Go len() by the public
        // bridge, so they are never negative; the guards below are
        // defensive for direct C callers and do not gate the Go API.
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
            // into the record during PX_insert_record.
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
        if (!ok) {
            for (int j = 0; j <= i; j++)
                doc->free(doc, arr[j]);
            doc->free(doc, arr);
            return -1;
        }
    }

    // PX_insert_record ignores the result of put_px_head
    // (pxb_paradox.c:2215), so the insert's failure is only visible
    // through the handler: the reset brackets the call together with the
    // pxerrors check below.
    gpx_table *tt = (gpx_table *)t;
    fresh_error_state(tt);
    int recno = PX_insert_record(doc, arr);

    for (int i = 0; i < numfields; i++)
        doc->free(doc, arr[i]);
    doc->free(doc, arr);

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
