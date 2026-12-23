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
	// name is the canonical spelling used in diagnostics, e.g. "CP866".
	name string
	// m is the charmap table. It is nil exactly when asciiOnly is set.
	m *charmap.Charmap
	// asciiOnly is set when the table code page is unknown: only bytes
	// 0x00-0x7F are accepted and decode as themselves.
	asciiOnly bool
}

// decode converts b into a UTF-8 string. A byte that the selected code
// page does not map produces an error wrapping ErrUndecodable, so callers
// can detect the case with errors.Is. Decoding a byte slice never returns
// a partial string: on error the result is empty.
//
// The decode is a direct look-up in the charmap table (every code page
// here is single-byte), which keeps the per-field cost to one buffer and
// the string conversion instead of a generic transform pipeline.
func (c codec) decode(b []byte) (string, error) {
	if c.asciiOnly {
		for _, x := range b {
			if x >= utf8.RuneSelf {
				return "", c.mapped(x, "the table code page is unknown, so only ASCII is accepted; reopen with WithEncoding")
			}
		}
		return string(b), nil
	}
	// Every rune in these code pages is at most two UTF-8 bytes.
	out := make([]byte, 0, 2*len(b))
	for _, x := range b {
		if x < utf8.RuneSelf {
			out = append(out, x)
			continue
		}
		// x/text leaves unmapped entries zero and maps others explicitly;
		// NUL and U+FFFD therefore mark bytes the code page cannot read.
		r := c.m.DecodeByte(x)
		if r == 0 || r == utf8.RuneError {
			return "", c.mapped(x, "the byte is not mapped by "+c.name)
		}
		out = utf8.AppendRune(out, r)
	}
	return string(out), nil
}

func (c codec) mapped(x byte, why string) error {
	return fmt.Errorf("byte 0x%02x: %s: %w", x, why, ErrUndecodable)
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
