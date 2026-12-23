// Run only in an empty scratch directory. Creates people.db, empty.db,
// nulls.db and alpha.db with the C API.
#include <paradox.h>
#include <string.h>

int main(void) {
    PX_boot();
    pxdoc_t *doc = PX_new();
    if (!doc) return 1;
    pxfield_t *fields = doc->malloc(doc, 2 * sizeof(*fields), "fixture fields");
    if (!fields) return 2;
    fields[0] = (pxfield_t){PX_strdup(doc, "ID"), pxfLong, 4, 0};
    fields[1] = (pxfield_t){PX_strdup(doc, "NAME"), pxfAlpha, 16, 0};
    if (!fields[0].px_fname || !fields[1].px_fname) return 3;
    if (PX_create_file(doc, fields, 2, "people.db", pxfFileTypNonIndexDB) < 0) return 4;
    int ids[] = {13, 87, 50};
    char *names[] = {"Ada", "Boris", "Clara"};
    for (int i = 0; i < 3; i++) {
        char data[20] = {0};
        PX_put_data_long(doc, data, 4, ids[i]);
        PX_put_data_alpha(doc, data + 4, 16, names[i]);
        if (PX_put_record(doc, data) < 0) return 5;
    }
    PX_delete(doc);
    doc = PX_new();
    if (!doc) return 6;
    fields = doc->malloc(doc, sizeof(*fields), "empty fixture field");
    if (!fields) return 7;
    fields[0] = (pxfield_t){PX_strdup(doc, "ID"), pxfLong, 4, 0};
    if (!fields[0].px_fname) return 8;
    if (PX_create_file(doc, fields, 1, "empty.db", pxfFileTypNonIndexDB) < 0) return 9;
    PX_delete(doc);
    doc = PX_new();
    if (!doc) return 10;
    fields = doc->malloc(doc, 2 * sizeof(*fields), "null fixture fields");
    if (!fields) return 11;
    fields[0] = (pxfield_t){PX_strdup(doc, "ID"), pxfLong, 4, 0};
    fields[1] = (pxfield_t){PX_strdup(doc, "NAME"), pxfAlpha, 16, 0};
    if (!fields[0].px_fname || !fields[1].px_fname) return 12;
    if (PX_create_file(doc, fields, 2, "nulls.db", pxfFileTypNonIndexDB) < 0) return 13;
    char data[20];
    // Record 0: NULL long next to a value.
    memset(data, 0, sizeof data);
    PX_put_data_long(doc, data, 0, 0); // len 0 stores NULL
    PX_put_data_alpha(doc, data + 4, 16, "Ada");
    if (PX_put_record(doc, data) < 0) return 14;
    // Record 1: zero long (not NULL) next to a NULL alpha.
    memset(data, 0, sizeof data);
    PX_put_data_long(doc, data, 4, 0);
    PX_put_data_alpha(doc, data + 4, 16, "");
    if (PX_put_record(doc, data) < 0) return 15;
    // Record 2: both fields NULL.
    memset(data, 0, sizeof data);
    if (PX_put_record(doc, data) < 0) return 16;
    // Record 3: negative long to cover the sign-bit path.
    memset(data, 0, sizeof data);
    PX_put_data_long(doc, data, 4, -13);
    PX_put_data_alpha(doc, data + 4, 16, "Neg");
    if (PX_put_record(doc, data) < 0) return 17;
    PX_delete(doc);
    doc = PX_new();
    if (!doc) return 18;
    fields = doc->malloc(doc, sizeof(*fields), "alpha fixture field");
    if (!fields) return 19;
    fields[0] = (pxfield_t){PX_strdup(doc, "NAME"), pxfAlpha, 6, 0};
    if (!fields[0].px_fname) return 20;
    if (PX_create_file(doc, fields, 1, "alpha.db", pxfFileTypNonIndexDB) < 0) return 21;
    // Six rows, one per behavior of an Alpha(6) field.
    const char *alphas[] = {"Ada  ", "  Ada", "   ", "Ada", "", "ABCDEF"};
    for (int i = 0; i < 6; i++) {
        char data[6] = {0};
        PX_put_data_alpha(doc, data, 6, (char *)alphas[i]);
        if (PX_put_record(doc, data) < 0) return 22;
    }
    PX_delete(doc);
    PX_shutdown();
    return 0;
}
