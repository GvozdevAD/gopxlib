// Test fixture only. Build with pxlib 0.6.10. Run in an empty scratch directory.
// Creates new files exclusively. Does not read or update an existing database.
#include <sys/types.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <paradox.h>

enum { width = 50, large_size = 5003 };

static void check(int ok, const char *why) {
    if (!ok) {
        fprintf(stderr, "generate_attachments: %s\n", why);
        exit(EXIT_FAILURE);
    }
}

static void add(pxdoc_t *doc, int id, const char *note, int n,
                const unsigned char *data, int m, short tail) {
    char buf[width] = {0};
    PX_put_data_long(doc, buf, 4, id);
    if (n) check(PX_put_data_blob(doc, buf+4, 26, (char *)note, n) == 0, "write NOTE");
    if (m) check(PX_put_data_blob(doc, buf+30, 18, (char *)data, m) == 0, "write DATA");
    PX_put_data_short(doc, buf+48, 2, tail);
    check(PX_put_record(doc, buf) >= 0, "PX_put_record");
}

int main(void) {
    PX_boot();
    check(PX_get_majorversion()==0 && PX_get_minorversion()==6 &&
          PX_get_subminorversion()==10, "requires pxlib 0.6.10");
    FILE *db = fopen("attachments.db", "w+bx");
    check(db != NULL, "use a new empty directory for the DB");
    FILE *mb = fopen("attachments.mb", "w+bx");
    check(mb != NULL, "use a new empty directory for the MB");
    pxdoc_t *doc = PX_new();
    check(doc != NULL, "PX_new");
    pxfield_t *f = doc->malloc(doc, 4*sizeof(*f), "attachments fields");
    check(f != NULL, "schema allocation");
    f[0] = (pxfield_t){PX_strdup(doc,"ID"),   pxfLong,     4,0};
    f[1] = (pxfield_t){PX_strdup(doc,"NOTE"), pxfMemoBLOb,26,0};
    f[2] = (pxfield_t){PX_strdup(doc,"DATA"), pxfBLOb,    18,0};
    f[3] = (pxfield_t){PX_strdup(doc,"TAIL"), pxfShort,    2,0};
    for (int i=0; i<4; i++) check(f[i].px_fname != NULL, "column name");
    check(PX_create_fp(doc, f, 4, db, pxfFileTypNonIndexDB)==0, "create DB");
    check(PX_set_tablename(doc,"attachments.db")==0, "table name");
    check(PX_set_value(doc,"codepage",1251)==0, "code page");
    check(PX_get_recordsize(doc)==width, "record size");
    check(PX_set_blob_fp(doc,mb)==0, "create MB for write-only fixture generation");
    check(doc->px_blob && doc->px_blob->mb_stream &&
          doc->px_blob->mb_stream->s.fp==mb, "unexpected blob stream");
    // In this pinned release the close flag governs stream metadata cleanup too.
    // Transfer ownership only for this known file stream. PX_delete closes mb.
    doc->px_blob->mb_stream->close = px_true;

    const unsigned char small[] = {0,0x41,0,0x42,0xff,0};
    const unsigned char exact[] = {0,1,0,0x80,0xff,2,3,0};
    unsigned char middle[32], large[large_size];
    const unsigned char nine[] = {0,1,2,3,0,5,0xff,7,0};
    for (size_t j=0; j<sizeof(middle); j++) middle[j]=(unsigned char)(j*17);
    for (size_t j=0; j<sizeof(large); j++) large[j]=(unsigned char)(j*37+11);
    large[0]=0; large[2048]=0; large[4096]=0; large[large_size-1]=0xff;
    const char hello[]="\xcf\xf0\xe8\xe2\xe5\xf2  ";
    const char external[]="\xcf\xf0\xe8\xe2\xe5\xf2 \xe8\xe7 Paradox\r\n\xd1\xf2\xf0\xee\xea\xe0 2  ";
    const char edge[]="\xc7\xe0\xef\xe8\xf1\xfc 0123456789";
    add(doc,11,hello,sizeof(hello)-1,small,sizeof(small),101);
    add(doc,22,NULL,0,NULL,0,-2);
    add(doc,33,"0123456789ABCDEF",16,exact,sizeof(exact),103);
    add(doc,44,external,sizeof(external)-1,middle,sizeof(middle),104);
    add(doc,55,edge,sizeof(edge)-1,large,sizeof(large),105);
    add(doc,66,NULL,0,nine,sizeof(nine),106);
    add(doc,77,"ABC\0D\r\n",7,NULL,0,107);

    // pxlib may leave the last type-2 block unpadded. Complete only that block.
    check(fseek(mb,0,SEEK_END)==0, "seek to end of MB");
    long length=ftell(mb);
    check(length>=13204 && length<=16384, "MB length");
    while (length++ < 16384) check(fputc(0,mb)!=EOF, "MB padding");
    check(fflush(mb)==0, "flush MB");
    PX_delete(doc);
    PX_shutdown();
    unsigned char b[4096];
    check(fseek(db,0,SEEK_SET)==0 && fread(b,1,sizeof(b),db)==sizeof(b) &&
          fgetc(db)==EOF && !ferror(db), "DB length");
    check(b[0]==width && b[1]==0 && b[2]==0 && b[3]==8 && b[6]==7 &&
          b[0x39]==0x0c && b[0x7a]==pxfMemoBLOb && b[0x7c]==pxfBLOb, "DB header");
    // Freeze fileUpdateTime in this generated Paradox 7 header.
    const unsigned char fixed[4] = {0x00,0xf1,0x53,0x65};
    check(fseek(db,0x60,SEEK_SET)==0 && fwrite(fixed,1,4,db)==4, "DB timestamp");
    check(fclose(db)==0, "close DB");
    return 0;
}
