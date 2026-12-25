package charset

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

// Charset is the encoding of a text.
type Charset int

const (
	// Unknown is the encoding of a text that is neither UTF-8 nor in the code
	// page of the locale, and that does not look Western either.
	Unknown Charset = iota
	// Binary is a file with a NUL byte and no byte order mark, which no
	// encoding here writes in a text.
	Binary
	// ASCII is the encoding of a text without a byte above 0x7F, which reads
	// the same in the other ones.
	ASCII
	// UTF8 is UTF-8, without a byte order mark.
	UTF8
	// UTF8BOM is UTF-8, after a byte order mark.
	UTF8BOM
	// UTF16 is UTF-16, in the byte order its mark tells.
	UTF16
	// Windows874 is the Thai code page.
	Windows874
	// Windows932 is the Japanese code page, Shift_JIS.
	Windows932
	// Windows949 is the Korean code page, which extends EUC-KR.
	Windows949
	// Windows950 is the traditional Chinese code page, Big5.
	Windows950
	// GB18030 is the simplified Chinese encoding, which extends the code page
	// 936.
	GB18030
	// Windows1250 is the Central European code page.
	Windows1250
	// Windows1251 is the Cyrillic code page.
	Windows1251
	// Windows1252 is the Western European code page.
	Windows1252
	// Windows1253 is the Greek code page.
	Windows1253
	// Windows1254 is the Turkish code page.
	Windows1254
	// Windows1255 is the Hebrew code page.
	Windows1255
	// Windows1256 is the Arabic code page.
	Windows1256
	// Windows1257 is the Baltic code page.
	Windows1257
	// Windows1258 is the Vietnamese code page.
	Windows1258
)

// chunkSize is the size of the reads of [Detect].
const chunkSize = 64 << 10

// Detect returns the encoding of the text r holds, which it reads from its
// start. The first that applies wins:
//
//  1. A byte order mark: [UTF8BOM] or [UTF16].
//  2. [Binary] for a file with a NUL byte.
//  3. [ASCII] or [UTF8] when the whole text is valid.
//  4. The code page [ForLocale] gives for locale, unless it is Windows-1252, or
//     a multi-byte one in which the text is not valid.
//  5. [Windows1252] when the text looks Western. See [westernText].
//  6. [Unknown].
//
// It holds one chunk of the text at a time, whatever its length.
func Detect(r io.Reader, locale string) (Charset, error) {
	page := ForLocale(locale)

	var (
		utf      utf8Text
		western  westernText
		double   *decodableText
		nonASCII bool
	)

	if isMultiByte(page) {
		double = newDecodableText(page)
	}

	buf := make([]byte, chunkSize)
	for first := true; ; first = false {
		n, err := io.ReadFull(r, buf)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return Unknown, fmt.Errorf("read text: %w", err)
		}

		chunk := buf[:n]
		if first {
			switch {
			case bytes.HasPrefix(chunk, []byte(utf8BOM)):
				return UTF8BOM, nil
			case bytes.HasPrefix(chunk, []byte("\xff\xfe")), bytes.HasPrefix(chunk, []byte("\xfe\xff")):
				return UTF16, nil
			}
		}

		if bytes.IndexByte(chunk, 0) >= 0 {
			return Binary, nil
		}

		utf.write(chunk)
		western.write(chunk)
		if double != nil {
			double.write(chunk)
		}

		nonASCII = nonASCII || !isASCII(chunk)

		if err != nil {
			break
		}
	}

	switch {
	case !nonASCII:
		return ASCII, nil
	case utf.valid():
		return UTF8, nil
	case double != nil && double.valid(), double == nil && page != Windows1252:
		return page, nil
	case western.looksWestern():
		return Windows1252, nil
	default:
		return Unknown, nil
	}
}

func isASCII(text []byte) bool {
	for _, b := range text {
		if b >= utf8.RuneSelf {
			return false
		}
	}

	return true
}

// utf8Text checks that a text written in chunks is valid UTF-8.
type utf8Text struct {
	invalid bool
	// tail holds the start of a character that the last chunk cut.
	tail []byte
}

func (t *utf8Text) write(chunk []byte) {
	if t.invalid {
		return
	}

	for len(t.tail) > 0 && len(chunk) > 0 {
		t.tail = append(t.tail, chunk[0])
		chunk = chunk[1:]

		if utf8.FullRune(t.tail) {
			t.invalid = !utf8.Valid(t.tail)
			t.tail = t.tail[:0]
		}
	}

	end := len(chunk)
	for i := 1; i < utf8.UTFMax && i <= len(chunk); i++ {
		if utf8.RuneStart(chunk[len(chunk)-i]) {
			if !utf8.FullRune(chunk[len(chunk)-i:]) {
				end = len(chunk) - i
			}

			break
		}
	}

	t.invalid = t.invalid || !utf8.Valid(chunk[:end])
	t.tail = append(t.tail, chunk[end:]...)
}

func (t *utf8Text) valid() bool {
	return !t.invalid && len(t.tail) == 0
}

// westernText tells whether a text of unknown encoding, written in chunks,
// looks Western, so that Windows-1252 shows it right.
//
// It counts the words with a byte above 0x7F. An accent is an exception in a
// Western word, while the words of another script hold no ASCII letter. A word
// is foreign when it has at least two bytes above 0x7F and no ASCII letter, or
// when these bytes are more than two thirds of its four letters or more, as the
// second byte of a character can be an ASCII letter in Shift_JIS and Big5. The
// text looks Western unless its foreign words outnumber the others.
//
// The bytes Windows-1252 gives to the usual quotes, dashes and spaces separate
// words. The bytes 0x81 to 0x83 start most Shift_JIS characters, and
// Windows-1252 has next to no use for them, so the byte that follows counts as
// above 0x7F too.
type westernText struct {
	foreign, accented int

	// high and low count the bytes above 0x7F and the ASCII letters of the
	// current word.
	high, low int

	// lead reports that the last byte was one of 0x81 to 0x83.
	lead bool
}

func (t *westernText) write(chunk []byte) {
	for _, b := range chunk {
		letter := b|0x20 >= 'a' && b|0x20 <= 'z'

		switch {
		case t.lead && b >= 0x40:
			t.high++
			t.lead = false
		case b >= 0x81 && b <= 0x83:
			t.high++
			t.lead = true
		case letter:
			t.low++
			t.lead = false
		case b >= utf8.RuneSelf && !isWesternPunctuation(b):
			t.high++
			t.lead = false
		default:
			t.endWord()
		}
	}
}

func (t *westernText) endWord() {
	letters := t.high + t.low

	switch {
	case t.high == 0:
	case t.high >= 2 && t.low == 0, letters >= 4 && 3*t.high > 2*letters:
		t.foreign++
	case t.low > 0:
		t.accented++
	}

	t.high, t.low, t.lead = 0, 0, false
}

func (t *westernText) looksWestern() bool {
	t.endWord()

	return t.foreign <= t.accented
}

// isWesternPunctuation reports whether Windows-1252 gives b to a character that
// can sit between two words, or next to another one above 0x7F.
func isWesternPunctuation(b byte) bool {
	switch b {
	case 0x80, // €
		0x84, 0x91, 0x92, 0x93, 0x94, 0xAB, 0xBB, // „ ‘ ’ “ ” « »
		0x85, 0x95, 0x96, 0x97, // … • – —
		0x99, // ™
		0xA0: // no-break space
		return true
	default:
		return false
	}
}
