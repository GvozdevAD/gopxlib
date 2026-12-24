// Run only in an empty scratch directory. Creates numbers.db: one record
// layout with adjacent Short, Long, AutoInc, Logical and Number fields.
// NULL is stored with length 0, so it is distinct from zero/false.
//
// Note: the output is not byte-for-byte reproducible. pxlib stamps the
// Paradox header's fileUpdateTime with time(NULL) at creation (px_head.c),
// so two runs differ in that 4-byte field. The schema and every record
// byte are identical across runs; only the header timestamp varies.
#include <paradox.h>
#include <string.h>

int main(void) {
	PX_boot();
	pxdoc_t *doc = PX_new();
	if(!doc)
		return 1;
	pxfield_t *fields = doc->malloc(doc, 5 * sizeof(*fields), "fixture fields");
	if(!fields)
		return 2;
	fields[0] = (pxfield_t){PX_strdup(doc, "S"), pxfShort, 2, 0};
	fields[1] = (pxfield_t){PX_strdup(doc, "L"), pxfLong, 4, 0};
	fields[2] = (pxfield_t){PX_strdup(doc, "A"), pxfAutoInc, 4, 0};
	fields[3] = (pxfield_t){PX_strdup(doc, "F"), pxfLogical, 1, 0};
	fields[4] = (pxfield_t){PX_strdup(doc, "N"), pxfNumber, 8, 0};
	for(int i = 0; i < 5; i++)
		if(!fields[i].px_fname)
			return 3;
	if(PX_create_file(doc, fields, 5, "numbers.db", pxfFileTypNonIndexDB) < 0)
		return 4;

	// (S, L, A, F, N) per record; the AutoInc values deliberately differ
	// from the row numbers so a row-number substitution is visible.
	struct rec { short s; int l; int a; int f; double n; int ns, nl, na, nf, nn; };
	const struct rec recs[5] = {
		{0, 0, 17, 0, 0.0, 0, 0, 0, 0, 0},                    // zeros and false, not NULL
		{0, 0, 0, 0, 0.0, 1, 1, 1, 1, 1},                     // all NULL
		{-13, -42, 42, 1, -13.25, 0, 0, 0, 0, 0},             // negative values
		{-32767, -2147483647, 99, 1, 1.0 + 1.0/4294967296.0, 0, 0, 0, 0, 0}, // bounds, 1 + 2^-32 needs float64
		{32767, 2147483647, 3, 0, 0.123456789, 0, 0, 0, 0, 0} // positive bounds
	};
	for(int i = 0; i < 5; i++) {
		char data[19];
		memset(data, 0, sizeof data);
		const struct rec *r = &recs[i];
		if(r->ns)
			PX_put_data_short(doc, data, 0, r->s);
		else
			PX_put_data_short(doc, data, 2, r->s);
		if(r->nl)
			PX_put_data_long(doc, data + 2, 0, r->l);
		else
			PX_put_data_long(doc, data + 2, 4, r->l);
		if(r->na)
			PX_put_data_long(doc, data + 6, 0, r->a);
		else
			PX_put_data_long(doc, data + 6, 4, r->a);
		if(r->nf)
			PX_put_data_byte(doc, data + 10, 0, r->f);
		else
			PX_put_data_byte(doc, data + 10, 1, r->f);
		if(r->nn)
			PX_put_data_double(doc, data + 11, 0, r->n);
		else
			PX_put_data_double(doc, data + 11, 8, r->n);
		if(PX_put_record(doc, data) < 0)
			return 10;
	}
	PX_delete(doc);
	PX_shutdown();
	return 0;
}
