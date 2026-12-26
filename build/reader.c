/* Independent test reader: prints the raw pxlib header values of a table
 * file, compiled against the same bundled pxlib 0.6.10 sources that the
 * Go package ships, without the Go bridge. It opens the file read-only
 * and changes nothing, so it can verify what another process (the
 * writer) actually persisted. */
#include <pxb_paradox.h>
#include <stdio.h>

int main(int argc, char **argv) {
    if (argc < 2)
        return 2;
    PX_boot();
    pxdoc_t *doc = PX_new3(NULL, NULL, NULL, NULL, NULL);
    if (!doc || PX_open_file(doc, argv[1]) != 0) {
        fprintf(stderr, "open %s failed\n", argv[1]);
        if (doc)
            PX_delete(doc);
        PX_shutdown();
        return 1;
    }
    float v = 0;
    int rc = PX_get_value(doc, "fileversion", &v);
    char *name = 0;
    int rcn = PX_get_parameter(doc, "tablename", &name);
    const pxhead_t *h = doc->px_head;
    printf("fileversion_px   %d\n", h ? (int)h->px_fileversion : -1);
    printf("fileversion_get  %d rc=%d\n", (int)(v * 10), rc);
    printf("codepage         %d\n", h ? (int)h->px_doscodepage : -1);
    printf("sortorder_raw    %d\n", h ? (int)(unsigned char)h->px_sortorder : -1);
    printf("sortorder_aschar %d\n", h ? (int)h->px_sortorder : -1);
    printf("encryption       %lu\n", h ? (unsigned long)h->px_encryption : 999);
    printf("writeprotected   %d\n", h ? (int)h->px_writeprotected : -1);
    printf("autoinc          %d\n", h ? (int)h->px_autoinc : -1);
    printf("numrecords       %d\n", PX_get_num_records(doc));
    printf("numfields        %d\n", PX_get_num_fields(doc));
    printf("tablename        [%s] rc=%d\n", name ? name : "(null)", rcn);
    PX_delete(doc);
    PX_shutdown();
    return 0;
}
