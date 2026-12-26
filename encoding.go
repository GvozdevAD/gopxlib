package gopxlib

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// codec decodes text in one fixed single-byte code page into UTF-8.
//
// A codec is immutable, so its methods are safe for concurrent use: one
// Table shares a single codec across all Rows and goroutines instead of
// re-creating a decoder for every field.
type codec struct {
	// name is the encoding label used in diagnostics.
	name string
	// m is the charmap table. It is nil exactly when asciiOnly is set.
	m *charmap.Charmap
	// asciiOnly is set when the table code page is unknown: only bytes
	// 0x00-0x7F are accepted and decode as themselves.
	asciiOnly bool
}

// decode turns a Go-owned single-byte string into UTF-8. All supported
// pages agree on ASCII, so an ASCII string can be returned unchanged.
func (c codec) decode(raw string) (string, error) {
	i := 0
	for i < len(raw) && raw[i] < utf8.RuneSelf {
		i++
	}
	if i == len(raw) {
		return raw, nil
	}
	if c.asciiOnly {
		return "", fmt.Errorf("byte 0x%02x with unknown code page: %w", raw[i], ErrUndecodable)
	}

	var out strings.Builder
	// Allow two bytes per remaining character for Cyrillic. WriteRune
	// grows the buffer as needed for three-byte characters such as €.
	out.Grow(i + 2*(len(raw)-i))
	out.WriteString(raw[:i])
	for ; i < len(raw); i++ {
		x := raw[i]
		if x < utf8.RuneSelf {
			out.WriteByte(x)
			continue
		}
		r := c.m.DecodeByte(x)
		if r == utf8.RuneError {
			return "", fmt.Errorf("byte 0x%02x is not mapped by %s: %w", x, c.name, ErrUndecodable)
		}
		out.WriteRune(r)
	}
	return out.String(), nil
}

// encode turns a UTF-8 string into the code page bytes. A rune outside
// the code page repertoire fails with ErrUndecodable: writing a
// replacement byte would corrupt the value silently.
func (c codec) encode(s string) ([]byte, error) {
	if c.asciiOnly {
		for _, r := range s {
			if r >= utf8.RuneSelf {
				return nil, fmt.Errorf("rune %U with unknown code page: %w", r, ErrUndecodable)
			}
		}
		return []byte(s), nil
	}
	out := make([]byte, 0, len(s))
	for _, r := range s {
		b, ok := c.m.EncodeRune(r)
		if !ok {
			return nil, fmt.Errorf("rune %U is not mapped by %s: %w", r, c.name, ErrUndecodable)
		}
		out = append(out, b)
	}
	return out, nil
}

// nameByCode resolves an explicit encoding name (case-insensitive, dashes,
// underscores, and spaces ignored) to a codec. The aliases cover the
// spellings users actually type.
var nameByCode = map[string]*charmap.Charmap{
	"850":         charmap.CodePage850,
	"cp850":       charmap.CodePage850,
	"ibm850":      charmap.CodePage850,
	"ibmcp850":    charmap.CodePage850,
	"866":         charmap.CodePage866,
	"cp866":       charmap.CodePage866,
	"ibm866":      charmap.CodePage866,
	"ibmcp866":    charmap.CodePage866,
	"1251":        charmap.Windows1251,
	"cp1251":      charmap.Windows1251,
	"windows1251": charmap.Windows1251,
	"1252":        charmap.Windows1252,
	"cp1252":      charmap.Windows1252,
	"windows1252": charmap.Windows1252,
}

// codeByPage maps the code page numbers stored in the Paradox header to
// codecs. Numbers without an entry fall back to ASCII in codecByPage.
var codeByPage = map[int]*charmap.Charmap{
	850:  charmap.CodePage850,
	866:  charmap.CodePage866,
	1251: charmap.Windows1251,
	1252: charmap.Windows1252,
}

// codecByName resolves an explicit user-supplied encoding name. An unknown
// name is an Open error: silently guessing a code page would corrupt text.
func codecByName(name string) (codec, error) {
	m, ok := nameByCode[foldName(name)]
	if !ok {
		return codec{}, fmt.Errorf("encoding %q: %w", name, ErrUnknownEncoding)
	}
	return codec{name: m.String(), m: m}, nil
}

// foldName normalizes a user-supplied encoding name for the alias lookup:
// lowercase, trimmed, without dashes, underscores, or spaces.
func foldName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.NewReplacer("-", "", "_", "", " ", "").Replace(name)
	return name
}

// codecByPage resolves the code page read from the Paradox header. Zero or
// unknown pages degrade to ASCII: such tables stay openable, and the first
// non-ASCII byte fails with ErrUndecodable.
func codecByPage(page int) codec {
	if m, ok := codeByPage[page]; ok {
		return codec{name: m.String(), m: m}
	}
	return codec{name: "ASCII", asciiOnly: true}
}
