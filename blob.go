package gopxlib

import (
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/GvozdevAD/gopxlib/internal/native"
)

// The .MB block layout is verified against the pxlib 0.6.10 reader:
//
//	type 2: one block group per large value. head[0] is 2, head[1:3] the
//	         count of 4096-byte blocks, head[3:7] the value size, then the
//	         value bytes. The blob reference carries the group offset and a
//	         0xFF slot marker.
//	type 3: a 16-byte header, then 64 five-byte slots (offset in 16-byte
//	         units, unit count, ..., final unit), then the payload area. A
//	         value of (units-1)*16 + last bytes starts at offset*16 and
//	         lives at byte offset*16 + 3 of the reference.
const (
	blobDescriptor = 10 // 32-bit offset + 32-bit size + 16-bit modification number
	mbBlockSize    = 4096
	mbType3Slots   = 64
	mbType3SlotLen = 5
	mbType3Table   = 12 + mbType3Slots*mbType3SlotLen
)

// blobStore resolves and reads the .MB file holding external blob values.
// A Table owns exactly one store behind a pointer, so copying a Table
// shares the same store and the same open file. The file is opened
// lazily on the first external read and closed by Table.Close.
type blobStore struct {
	dbPath   string   // table path, for error messages
	explicit string   // from WithBlobFile; no fallback when set
	auto     []string // same-stem ".mb" then ".MB" candidates

	mu sync.Mutex
	f  *os.File
}

func newBlobStore(explicit, dbPath string) *blobStore {
	s := &blobStore{explicit: explicit, dbPath: dbPath}
	if explicit == "" {
		if ext := filepath.Ext(dbPath); ext != "" {
			stem := dbPath[:len(dbPath)-len(ext)]
			s.auto = []string{stem + ".mb", stem + ".MB"}
		}
	}
	return s
}

// open returns the store's file, opening it on first use. With an
// explicit path only that path is tried; otherwise the automatic
// candidates in order. Open never creates a file.
func (s *blobStore) open() (*os.File, error) {
	paths := s.auto
	if s.explicit != "" {
		paths = []string{s.explicit}
	}
	if s.f != nil {
		return s.f, nil
	}
	var first error
	for i, p := range paths {
		f, err := os.Open(p)
		if err == nil {
			s.f = f
			return f, nil
		}
		if i == 0 {
			first = err
		}
	}
	if first == nil {
		return nil, &os.PathError{Op: "open", Path: s.dbPath, Err: fs.ErrNotExist}
	}
	return nil, first
}

// close releases the file if it was opened. It is idempotent.
func (s *blobStore) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f != nil {
		s.f.Close() // read-only file; a close error carries no information
		s.f = nil
	}
}

// readExternal fetches one external value described by a blob reference.
// The low byte of the reference selects the slot in a type 3 block; the
// rest is the block offset in the file.
func (s *blobStore) readExternal(ref, size uint32) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.open()
	if err != nil {
		return nil, err
	}
	return readBlob(f, ref, size)
}

// readBlob locates and reads one external value in an open MB file. It
// validates the block type, slot index, declared sizes, and data range
// before allocating the value buffer, so a corrupt block cannot
// over-allocate or read outside the file.
func readBlob(f *os.File, ref, size uint32) ([]byte, error) {
	offset := int64(ref & 0xFFFFFF00)
	slot := int(ref & 0xFF)
	if offset == 0 {
		return nil, fmt.Errorf("blob reference 0x%08x points to the start of the file", ref)
	}
	var head [3]byte
	if err := readMB(f, head[:], offset); err != nil {
		return nil, err
	}
	switch head[0] {
	case 2:
		if slot != 0xFF {
			return nil, fmt.Errorf("blob reference 0x%08x selects slot %d in a type 2 block at file offset %d", ref, slot, offset)
		}
		var hdr [6]byte
		if err := readMB(f, hdr[:], offset+3); err != nil {
			return nil, err
		}
		blobLen := binary.LittleEndian.Uint32(hdr[:4])
		if blobLen != size {
			return nil, fmt.Errorf("type 2 block at file offset %d holds %d bytes, but the record stores %d", offset, blobLen, size)
		}
		blocks := binary.LittleEndian.Uint16(head[1:3])
		need := (blobLen+8)/mbBlockSize + 1
		if uint32(blocks) < need {
			return nil, fmt.Errorf("type 2 block at file offset %d spans %d blocks but its header declares %d", offset, (blobLen+8)/mbBlockSize+1, blocks)
		}
		out := make([]byte, blobLen)
		if err := readMB(f, out, offset+9); err != nil {
			return nil, err
		}
		return out, nil
	case 3:
		if slot >= mbType3Slots {
			return nil, fmt.Errorf("blob reference 0x%08x selects slot %d of a type 3 block with %d slots", ref, slot, mbType3Slots)
		}
		var s [mbType3SlotLen]byte
		if err := readMB(f, s[:], offset+12+int64(slot)*mbType3SlotLen); err != nil {
			return nil, err
		}
		units := int(s[1])
		last := int(s[4])
		if units == 0 || last == 0 || last > 16 {
			return nil, fmt.Errorf("type 3 block at file offset %d has an invalid slot %d", offset, slot)
		}
		slotLen := (units-1)*16 + last
		if slotLen != int(size) {
			return nil, fmt.Errorf("type 3 block at file offset %d slot %d holds %d bytes, but the record stores %d", offset, slot, slotLen, size)
		}
		start := int(s[0]) * 16
		if start < mbType3Table || start+slotLen > mbBlockSize {
			return nil, fmt.Errorf("type 3 block at file offset %d slot %d data range %d:%d escapes the block", offset, slot, start, start+slotLen)
		}
		out := make([]byte, slotLen)
		if err := readMB(f, out, offset+int64(start)); err != nil {
			return nil, err
		}
		return out, nil
	default:
		return nil, fmt.Errorf("blob block at file offset %d has unknown type %d", offset, head[0])
	}
}

// readMB reads len(p) bytes at file offset off. A short read is
// io.ErrUnexpectedEOF.
func readMB(f *os.File, p []byte, off int64) error {
	n, err := f.ReadAt(p, off)
	if n < len(p) {
		return fmt.Errorf("read blob file at offset %d: %w", off, io.ErrUnexpectedEOF)
	}
	if err != nil {
		return fmt.Errorf("read blob file at offset %d: %w", off, err)
	}
	return nil
}

// readBlobValue decodes one BLOB or MemoBLOB field from the raw field
// bytes (value prefix plus descriptor) and returns its value: nil for a
// NULL field, a decoded string for Memo, and a fresh []byte for BLOB.
func (t *Table) readBlobValue(index int, name string, v native.Value) (any, error) {
	raw := v.Blob
	if len(raw) < blobDescriptor {
		return nil, fmt.Errorf("read record %d: field %q: blob descriptor is %d bytes, need %d", index, name, len(raw), blobDescriptor)
	}
	leader := len(raw) - blobDescriptor
	descriptor := raw[leader:]
	ref := binary.LittleEndian.Uint32(descriptor)
	size := binary.LittleEndian.Uint32(descriptor[4:8])
	if size == 0 {
		return nil, nil
	}
	var data []byte
	if int(size) <= leader {
		data = make([]byte, size)
		copy(data, raw[:size])
	} else {
		got, err := t.blob.readExternal(ref, size)
		if err != nil {
			return nil, fmt.Errorf("read record %d: field %q: %w", index, name, err)
		}
		data = got
	}
	if v.Kind == native.KindMemoBLOB {
		s, err := t.data.decode(string(data))
		if err != nil {
			return nil, fmt.Errorf("read record %d: field %q: %w", index, name, err)
		}
		return s, nil
	}
	return data, nil
}
