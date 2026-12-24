// Build with the project's pxlib 0.6.10. Run in an empty scratch directory.
// Creates amounts.db exclusively. No input database is opened.
#include <sys/types.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <paradox.h>

enum { width = 53, columns = 6, file_bytes = 4096 };

static void require(int ok, const char *what) {
    if (!ok) {
        fprintf(stderr, "generate_amounts: %s\n", what);
        exit(EXIT_FAILURE);
    }
}

// Input is an exact integer coefficient. The decimal point is implicit.
// Pack 32 decimal digits independently of the reader, without floating point.
static void packed(unsigned char *dst, int scale, const char *digits) {
    memset(dst, 0, 17);
    if (!digits) return;
    int neg = *digits == '-';
    digits += neg;
    size_t n = strlen(digits);
    require(n > 0 && n <= 32 && scale >= 0 && scale <= 32, "invalid BCD input");
    dst[0] = (unsigned char)((neg ? 0x40 : 0xc0) | scale);
    for (size_t i = 0; i < 32; ++i) {
        int d = i < 32 - n ? 0 : digits[i - (32 - n)] - '0';
        require(d >= 0 && d <= 9, "invalid BCD digit");
        if (neg) d ^= 15;
        dst[1 + i/2] |= (unsigned char)(d << ((i & 1) ? 0 : 4));
    }
}

struct row {
    int id, null_price;
    double price;
    const char *amount4, *whole;
    unsigned char data[5], tail[2];
};

static const struct row rows[] = {
    {13, 0, -42.125, "-1234500", "42",
        {0x00, 0x41, 0x00, 0x42, 0xff}, {0x00, 0x7f}},
    {87, 0, 0.0, "0", "0",
        {0x78, 0x00, 0x79, 0x80, 0x00}, {0x7f, 0x01}},
    {-42, 1, 0.0, NULL, NULL,
        {0x00, 0x00, 0x00, 0x00, 0x00}, {0xaa, 0x00}},
    {50, 0, 0.0001, "12345678901234567890123456789012", "-97",
        {0xff, 0xfe, 0x00, 0x00, 0x01}, {0x00, 0x00}},
    {21, 0, 123.4567, "-1", "9007199254740993",
        {0x41, 0x42, 0x43, 0x00, 0x80}, {0x55, 0xaa}},
};

int main(void) {
    PX_boot();
    require(PX_get_majorversion() == 0 && PX_get_minorversion() == 6 &&
        PX_get_subminorversion() == 10, "requires pxlib 0.6.10");
    FILE *out = fopen("amounts.db", "w+bx");
    require(out != NULL, "cannot create amounts.db (use a new empty directory)");
    pxdoc_t *doc = PX_new();
    require(doc != NULL, "PX_new");
    pxfield_t *f = doc->malloc(doc, columns * sizeof(*f), "amounts schema");
    require(f != NULL, "allocating schema");
    f[0] = (pxfield_t){PX_strdup(doc, "ID"),     pxfLong,     4, 0};
    f[1] = (pxfield_t){PX_strdup(doc, "PRICE"),  pxfCurrency, 8, 0};
    f[2] = (pxfield_t){PX_strdup(doc, "DATA"),   pxfBytes,    5, 0};
    f[3] = (pxfield_t){PX_strdup(doc, "EXACT"),  pxfBCD,     17, 4};
    f[4] = (pxfield_t){PX_strdup(doc, "WHOLE"),  pxfBCD,     17, 0};
    f[5] = (pxfield_t){PX_strdup(doc, "TAIL"),   pxfBytes,    2, 0};
    for (int i = 0; i < columns; ++i) require(f[i].px_fname != NULL, "PX_strdup");
    require(PX_create_fp(doc, f, columns, out, pxfFileTypNonIndexDB) == 0, "PX_create_fp");
    require(PX_set_tablename(doc, "amounts.db") == 0, "PX_set_tablename");
    require(PX_get_recordsize(doc) == width, "record size");
    for (size_t i = 0; i < sizeof(rows)/sizeof(*rows); ++i) {
        const struct row *r = &rows[i];
        unsigned char record[width] = {0};
        PX_put_data_long(doc, (char *)record, 4, r->id);
        PX_put_data_double(doc, (char *)record + 4, r->null_price ? 0 : 8, r->price);
        memcpy(record + 12, r->data, 5);
        packed(record + 17, 4, r->amount4);
        packed(record + 34, 0, r->whole);
        memcpy(record + 51, r->tail, 2);
        require(PX_put_record(doc, (char *)record) >= 0, "PX_put_record");
    }
    PX_delete(doc); // Frees the schema. PX_create_fp leaves the FILE with us.
    PX_shutdown();

    unsigned char bytes[file_bytes];
    require(fseek(out, 0, SEEK_SET) == 0, "seek");
    require(fread(bytes, 1, sizeof(bytes), out) == sizeof(bytes), "short output");
    require(fgetc(out) == EOF && !ferror(out), "unexpected length");
    // Only this generated Paradox 7 header. fileUpdateTime is a 32-bit
    // little-endian field at sizeof(TPxHeader) + 8. Fix it to 1700000000.
    require(bytes[0] == width && bytes[1] == 0 && bytes[2] == 0 && bytes[3] == 8 &&
        bytes[6] == 5 && bytes[0x39] == 0x0c && bytes[0x78] == pxfLong &&
        bytes[0x7e] == pxfBCD && bytes[0x7f] == 4, "unexpected file layout");
    const unsigned char fixed[4] = {0x00, 0xf1, 0x53, 0x65};
    require(fseek(out, 0x60, SEEK_SET) == 0, "seek to timestamp");
    require(fwrite(fixed, 1, sizeof(fixed), out) == sizeof(fixed), "write timestamp");
    require(fclose(out) == 0, "close");
    return 0;
}
