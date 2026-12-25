package charset

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// utf8BOM is the UTF-8 byte order mark.
const utf8BOM = "\xef\xbb\xbf"

// encodings maps the code pages to their decoder. It has none for the
// encodings that need no conversion.
var encodings = map[Charset]encoding.Encoding{
	UTF8:        encoding.Nop,
	Windows874:  charmap.Windows874,
	Windows932:  japanese.ShiftJIS,
	Windows949:  korean.EUCKR,
	Windows950:  traditionalchinese.Big5,
	GB18030:     simplifiedchinese.GB18030,
	Windows1250: charmap.Windows1250,
	Windows1251: charmap.Windows1251,
	Windows1252: charmap.Windows1252,
	Windows1253: charmap.Windows1253,
	Windows1254: charmap.Windows1254,
	Windows1255: charmap.Windows1255,
	Windows1256: charmap.Windows1256,
	Windows1257: charmap.Windows1257,
	Windows1258: charmap.Windows1258,
}

// Convertible reports whether [WriteUTF8] converts a text with the encoding c.
// A text in ASCII or with a byte order mark needs no conversion, and one whose
// encoding is unknown has none.
func (c Charset) Convertible() bool {
	_, ok := encodings[c]

	return ok
}

// WriteUTF8 writes to w the text of r, which has the encoding c, as UTF-8 with
// a byte order mark. c must be [Charset.Convertible].
func WriteUTF8(w io.Writer, r io.Reader, c Charset) error {
	enc, ok := encodings[c]
	if !ok {
		return errors.New("no conversion from this encoding to UTF-8")
	}

	out := bufio.NewWriterSize(w, chunkSize)

	_, err := out.WriteString(utf8BOM)
	if err != nil {
		return fmt.Errorf("write byte order mark: %w", err)
	}

	_, err = io.Copy(out, enc.NewDecoder().Reader(r))
	if err != nil {
		return fmt.Errorf("convert text to UTF-8: %w", err)
	}

	err = out.Flush()
	if err != nil {
		return fmt.Errorf("write text: %w", err)
	}

	return nil
}

// Head returns the text of b, the first bytes of a file with the encoding c,
// without its byte order mark. The text is not valid UTF-8 where b cuts its last
// character, nor past ASCII when the encoding is unknown.
func Head(b []byte, c Charset) string {
	enc, ok := encodings[c]
	if c == UTF16 {
		enc, ok = unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM), true
	}

	if ok {
		// A decoder of this package replaces what it cannot read, and fails on
		// nothing.
		b, _ = enc.NewDecoder().Bytes(b)
	}

	return strings.TrimPrefix(string(b), utf8BOM)
}

func isMultiByte(c Charset) bool {
	switch c { //nolint:exhaustive // the others have one byte a character, or no code page.
	case Windows932, Windows949, Windows950, GB18030:
		return true
	default:
		return false
	}
}

// decodableText checks that a text written in chunks is valid in a multi-byte
// encoding: its decoder replaces none of its characters.
type decodableText struct {
	invalid bool
	writer  *transform.Writer
}

func newDecodableText(c Charset) *decodableText {
	t := &decodableText{}
	t.writer = transform.NewWriter(replacementFinder{&t.invalid}, encodings[c].NewDecoder())

	return t
}

func (t *decodableText) write(chunk []byte) {
	if t.invalid {
		return
	}

	_, err := t.writer.Write(chunk)
	t.invalid = t.invalid || err != nil
}

func (t *decodableText) valid() bool {
	err := t.writer.Close()

	return !t.invalid && err == nil
}

// replacementFinder is a writer that sets found when it receives U+FFFD, which
// a decoder writes for a character it does not know. A decoder never cuts a
// character between two writes.
type replacementFinder struct {
	found *bool
}

func (f replacementFinder) Write(p []byte) (int, error) {
	for i := 0; i < len(p); {
		r, size := utf8.DecodeRune(p[i:])
		if r == utf8.RuneError {
			*f.found = true
			break
		}

		i += size
	}

	return len(p), nil
}
