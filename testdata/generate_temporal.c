// Build with pxlib 0.6.10 and run in an empty scratch directory.
// Creates temporal.db exclusively. No input database is opened.
#include <sys/types.h>
#include <stdio.h>
#include <stdlib.h>
#include <paradox.h>

enum { width = 20, columns = 4, file_size = 4096 };

// One-based Gregorian day numbers and integer milliseconds. -1 is a test
// input marker for NULL. The stored NULL uses the pxlib length-zero API.
static const struct {
    int day, clock_ms;
    long long stamp_ms;
    int id;
} rows[] = {
    {730179, 86399999,  63087551999999LL,  42},
    {730180,        0,  63087552000000LL,   7},
    {    -1,       -1,                -1, -12},
    {693654, 45296789,  62135683200001LL,  22},
    {693655,        1,  62135683199999LL,  93},
    {     1,        0,          86400000,   1},
    {3652059,86399999, 315537983999999LL,  99},
    {    -1,        0,  63845721000123LL,  -9},
    {719163,       -1,  62135683200000LL,   3},
    {719162,        1,                -1,  34}
};

static void require(int ok, const char *what) {
    if (!ok) {
        fprintf(stderr, "generate_temporal: %s\n", what);
        exit(EXIT_FAILURE);
    }
}

int main(void) {
    PX_boot();
    require(PX_get_majorversion() == 0 && PX_get_minorversion() == 6 &&
            PX_get_subminorversion() == 10, "requires pxlib 0.6.10");
    FILE *out = fopen("temporal.db", "w+bx");
    require(out != NULL, "use a new empty directory");
    pxdoc_t *doc = PX_new();
    require(doc != NULL, "PX_new");
    pxfield_t *f = doc->malloc(doc, columns * sizeof(*f), "temporal schema");
    require(f != NULL, "schema allocation");
    f[0] = (pxfield_t){PX_strdup(doc, "DAY"),   pxfDate,      4, 0};
    f[1] = (pxfield_t){PX_strdup(doc, "CLOCK"), pxfTime,      4, 0};
    f[2] = (pxfield_t){PX_strdup(doc, "STAMP"), pxfTimestamp, 8, 0};
    f[3] = (pxfield_t){PX_strdup(doc, "ID"),    pxfLong,      4, 0};
    for (int i = 0; i < columns; i++) require(f[i].px_fname != NULL, "field name");
    require(PX_create_fp(doc, f, columns, out, pxfFileTypNonIndexDB) == 0, "PX_create_fp");
    require(PX_set_tablename(doc, "temporal.db") == 0, "PX_set_tablename");
    require(PX_get_recordsize(doc) == width, "record size");
    for (size_t i = 0; i < sizeof(rows)/sizeof(rows[0]); i++) {
        char buf[width] = {0};
        PX_put_data_long(doc, buf,      rows[i].day < 0 ? 0 : 4, rows[i].day);
        PX_put_data_long(doc, buf + 4,  rows[i].clock_ms < 0 ? 0 : 4, rows[i].clock_ms);
        PX_put_data_double(doc, buf + 8, rows[i].stamp_ms < 0 ? 0 : 8, (double)rows[i].stamp_ms);
        PX_put_data_long(doc, buf + 16, 4, rows[i].id);
        require(PX_put_record(doc, buf) >= 0, "PX_put_record");
    }
    PX_delete(doc); // Frees the schema. PX_create_fp leaves the FILE with us.
    PX_shutdown();

    // Freeze fileUpdateTime only for this generated Paradox 7 header.
    unsigned char b[file_size];
    require(fseek(out, 0, SEEK_SET) == 0, "seek");
    require(fread(b, 1, sizeof(b), out) == sizeof(b), "short output");
    require(fgetc(out) == EOF && !ferror(out), "unexpected length");
    require(b[0] == width && b[1] == 0 && b[2] == 0 && b[3] == 8 &&
            b[6] == 10 && b[0x39] == 0x0c && b[0x78] == pxfDate &&
            b[0x7a] == pxfTime && b[0x7c] == pxfTimestamp && b[0x7e] == pxfLong,
            "unexpected header layout");
    const unsigned char fixed[4] = {0x00, 0xf1, 0x53, 0x65};
    require(fseek(out, 0x60, SEEK_SET) == 0, "seek to fileUpdateTime");
    require(fwrite(fixed, 1, sizeof(fixed), out) == sizeof(fixed), "write fileUpdateTime");
    require(fclose(out) == 0, "close");
    return 0;
}
