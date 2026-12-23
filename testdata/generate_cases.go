// Command generate builds independent test cases from the starter people.db.
// The offsets below describe only that fixture. Do not use them in a reader.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 3 {
		log.Fatal("usage: go run generate.go people.db new-directory")
	}
	src, err := os.ReadFile(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	order := binary.LittleEndian
	if len(src) != 4096 || order.Uint16(src[0:]) != 20 || order.Uint16(src[2:]) != 2048 ||
		order.Uint32(src[6:]) != 3 || src[0x39] != 0x0c || order.Uint16(src[0x6a:]) != 1252 ||
		!bytes.Equal(src[0x78:0x7c], []byte{4, 4, 1, 16}) ||
		string(src[0x18d:0x195]) != "ID\x00NAME\x00" {
		log.Fatal("expected the original 4096-byte people.db with ID and NAME")
	}
	const header, blockHeader, record = 2048, 6, 20
	const start = header + blockHeader
	const third = start + 2*record
	if order.Uint16(src[header+4:]) != 40 ||
		string(src[start+4:start+8]) != "Ada\x00" ||
		string(src[third+4:third+10]) != "Clara\x00" {
		log.Fatal("unexpected data layout in people.db")
	}
	out := os.Args[2]
	if err := os.Mkdir(out, 0755); err != nil {
		log.Fatal(err)
	}
	save := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(out, name+".db"), data, 0644); err != nil {
			log.Fatal(err)
		}
	}
	// The third record is indexed but its backing bytes are missing or partial.
	save("cut-before", src[:third])
	save("cut-inside", src[:third+4+3])
	short := bytes.Clone(src)
	order.PutUint16(short[header+4:], record)
	save("short-block", short)
	// These byte strings are fixed input, independent of the Go decoder under test.
	const ru866 = "\x8f\xe0\xa8\xa2\xa5\xe2"
	const ru1251 = "\xcf\xf0\xe8\xe2\xe5\xf2"
	for _, tc := range []struct {
		name        string
		page        uint16
		field, data string
	}{
		{"cp866", 866, "NAME", ru866},
		{"cp1251", 1251, "NAME", ru1251},
		{"cp850", 850, "NAME", "Caf\x82 \x9b"},
		{"cp1252", 1252, "NAME", "Caf\xe9 \xf8"},
		{"override", 1252, "NAME", ru866},
		{"mixed", 866, "\xd2\xc5\xcc\xc0", ru866},
		{"unknown", 0, "NAME", ru1251},
		{"spaces", 1252, "NAME", "  Ada  "},
	} {
		if len(tc.field) != 4 || len(tc.data) > 16 {
			log.Fatal("bad case ", tc.name)
		}
		b := bytes.Clone(src)
		order.PutUint16(b[0x6a:], tc.page)
		copy(b[0x190:0x194], tc.field)
		cell := b[start+4 : start+record]
		clear(cell)
		copy(cell, tc.data)
		save(tc.name, b)
	}
	fmt.Println("Created fixtures in", out)
}
