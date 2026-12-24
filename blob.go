package gopxlib

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/GvozdevAD/gopxlib/internal/native"
)

// pxlib 0.6.10 uses a nine-byte header followed by the type 2 payload.
// Type 3 has a twelve-byte header followed by 64 five-byte slots.
// Each slot locates a value in 16-byte units relative to its block.
const (
	blobDescriptor = 10 // 32-bit offset + 32-bit size + 16-bit modification number
	mbBlockSize    = 4096
	mbType3Slots   = 64
	mbType3SlotLen = 5
	mbType3Header  = 12
	mbType3Table   = mbType3Header + mbType3Slots*mbType3SlotLen
)

// blobStore resolves and reads the .MB file holding external blob values.
// Tables with Memo or BLOB fields own one store. Copies of a Table
// share the same store and the same open file. The file is opened
// lazily on the first external read and closed by Table.Close.
type blobStore struct {
	auto   []string // ordered paths, resolved at Open
	mu     sync.Mutex
	f      *os.File
	closed bool
}

// Keep path components intact on Unix. A symlink followed by ".." must
// be resolved by the filesystem, just as it is when opening the DB.
// filepath.Abs and filepath.Join would remove that pair before the open.
func bindBlobPath(path string) (string, error) {
	if filepath.Separator != '/' {
		// Preserve Windows volume and drive-relative path handling.
		return filepath.Abs(path)
	}
	if filepath.IsAbs(path) {
		return path, nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if dir == "/" {
		return dir + path, nil
	}
	return dir + "/" + path, nil
}

// Resolve relative paths now. A later change of working directory must
// never pair this DB with a same-named MB in another directory.
func newBlobStore(explicit, dbPath string) (*blobStore, error) {
	if explicit != "" {
		path, err := bindBlobPath(explicit)
		if err != nil {
			return nil, err
		}
		return &blobStore{auto: []string{path}}, nil
	}
	path, err := bindBlobPath(dbPath)
	if err != nil {
		return nil, err
	}
	stem := path[:len(path)-len(filepath.Ext(path))]
	return &blobStore{auto: []string{stem + ".mb", stem + ".MB"}}, nil
}

// open requires the store lock. Only absence permits trying a second path.
func (s *blobStore) open() (*os.File, error) {
	if s.closed {
		return nil, ErrClosed
	}
	if s.f != nil {
		return s.f, nil
	}
	var first error
	for _, path := range s.auto {
		f, err := os.Open(path)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
			if first == nil {
				first = err
			}
			continue
		}
		if err := checkMBHeader(f); err != nil {
			_ = f.Close()
			return nil, err
		}
		s.f = f
		return f, nil
	}
	if first == nil {
		return nil, fs.ErrNotExist
	}
	return nil, first
}

// close is terminal, even if an in-flight Read has copied its DB record
// but has not yet started to resolve the external value.
func (s *blobStore) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.f == nil {
		return nil
	}
	f := s.f
	s.f = nil
	return f.Close()
}

// Check the layout before interpreting absolute offsets and slot sizes.
// Only the unencrypted 4 KiB variant is supported by this reader.
func checkMBHeader(f *os.File) error {
	var h [21]byte
	if err := readMB(f, h[:], 0); err != nil {
		return err
	}
	u := binary.LittleEndian
	if h[0] != 0 || u.Uint16(h[1:3]) != 1 {
		return errors.New("invalid MB header block")
	}
	if u.Uint16(h[11:13]) != mbBlockSize || u.Uint16(h[13:15]) != mbBlockSize ||
		h[16] != 16 || u.Uint16(h[17:19]) != mbType3Slots {
		return fmt.Errorf("unsupported MB block layout: %w", ErrUnsupported)
	}
	return nil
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
	if offset < mbBlockSize || offset%mbBlockSize != 0 {
		return nil, fmt.Errorf("invalid MB block offset %d", offset)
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
		if err := checkType2Size(blobLen, blocks); err != nil {
			return nil, fmt.Errorf("MB block at file offset %d: %w", offset, err)
		}
		return readPayload(f, offset+9, int64(blobLen))
	case 3:
		if binary.LittleEndian.Uint16(head[1:3]) != 1 {
			return nil, fmt.Errorf("invalid type 3 block count at offset %d", offset)
		}
		if slot >= mbType3Slots {
			return nil, fmt.Errorf("blob reference 0x%08x selects slot %d of a type 3 block with %d slots", ref, slot, mbType3Slots)
		}
		var s [mbType3SlotLen]byte
		if err := readMB(f, s[:], offset+mbType3Header+int64(slot)*mbType3SlotLen); err != nil {
			return nil, err
		}
		units := int(s[1])
		last := int(s[4])
		if units == 0 || last == 0 || last > 16 {
			return nil, fmt.Errorf("type 3 block at file offset %d has an invalid slot %d", offset, slot)
		}
		slotLen := (units-1)*16 + last
		if uint32(slotLen) != size {
			return nil, fmt.Errorf("type 3 block at file offset %d slot %d holds %d bytes, but the record stores %d", offset, slot, slotLen, size)
		}
		start := int(s[0]) * 16
		if start < mbType3Table || start+slotLen > mbBlockSize {
			return nil, fmt.Errorf("type 3 block at file offset %d slot %d data range %d:%d escapes the block", offset, slot, start, start+slotLen)
		}
		return readPayload(f, offset+int64(start), int64(slotLen))
	default:
		return nil, fmt.Errorf("blob block at file offset %d has unknown type %d", offset, head[0])
	}
}

// The count is a uint16 in the MB file. Widen before arithmetic so the
// header plus a uint32 payload cannot wrap, including on 32-bit hosts.
func checkType2Size(length uint32, blocks uint16) error {
	if int64(length)+9 > int64(blocks)*mbBlockSize {
		return fmt.Errorf("type 2 payload of %d bytes does not fit %d blocks", length, blocks)
	}
	return nil
}

// Validate against the same open handle before allocating. A later short
// read still fails in readMB. No full-size padding is needed after the value.
func readPayload(f *os.File, off, n int64) ([]byte, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if off < 0 || n < 0 || off > st.Size() || n > st.Size()-off {
		return nil, fmt.Errorf("read blob file at offset %d: %w", off, io.ErrUnexpectedEOF)
	}
	// Both callers have bounded n to the capacity of a uint16 block count.
	buf := make([]byte, n)
	if err := readMB(f, buf, off); err != nil {
		return nil, err
	}
	return buf, nil
}

// readMB preserves non-EOF errors, including errors from invalid handles.
func readMB(f *os.File, p []byte, off int64) error {
	n, err := f.ReadAt(p, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read blob file at offset %d: %w", off, err)
	}
	if n != len(p) {
		return fmt.Errorf("read blob file at offset %d: %w", off, io.ErrUnexpectedEOF)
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
	if size <= uint32(leader) {
		// The native layer already copied this field into Go-owned memory.
		data = raw[:size:size]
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
