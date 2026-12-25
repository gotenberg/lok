package lok

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strconv"
)

// objectHeadSize holds most of the objects LibreOffice writes, and the
// dictionary of its streams.
const objectHeadSize = 4096

// pdfObject is the place of an object in the file.
type pdfObject struct {
	number       int
	offset, size int64
}

// objects returns the objects of the PDF in the order of the file.
func (pdf *writtenPDF) objects() []pdfObject {
	var objects []pdfObject
	for i, offset := range pdf.offsets {
		if offset > 0 {
			objects = append(objects, pdfObject{number: i, offset: offset})
		}
	}

	slices.SortFunc(objects, func(a, b pdfObject) int { return cmp.Compare(a.offset, b.offset) })

	for i := range objects {
		end := pdf.xref
		if i+1 < len(objects) {
			end = objects[i+1].offset
		}

		objects[i].size = end - objects[i].offset
	}

	return objects
}

// tokens returns the tokens of an object, those of its dictionary for a stream,
// whose data it does not read.
func (pdf *writtenPDF) tokens(o pdfObject) ([]pdfToken, error) {
	for size := min(objectHeadSize, o.size); ; size = min(2*size, o.size) {
		text, err := readAt(pdf.src, o.offset, size)
		if err != nil {
			return nil, err
		}

		tokens, end := tokenize(text)

		if end {
			return tokens, nil
		}

		if size == o.size {
			return nil, fmt.Errorf("%w: object %d without an end", errUnexpectedPDF, o.number)
		}
	}
}

// tokensOf returns the tokens of the object with that number.
func (pdf *writtenPDF) tokensOf(number int) ([]pdfToken, error) {
	if number < 1 || number >= len(pdf.offsets) || pdf.offsets[number] == 0 {
		return nil, fmt.Errorf("%w: a reference to object %d", errUnexpectedPDF, number)
	}

	return pdf.tokens(pdfObject{number: number, offset: pdf.offsets[number], size: pdf.xref - pdf.offsets[number]})
}

// catalog returns the tokens of the object the others hang from.
func (pdf *writtenPDF) catalog() ([]pdfToken, error) {
	trailer, _ := tokenize(pdf.trailer)
	return pdf.tokensOf(reference(valueOf(trailer, "/Root")))
}

// pages returns the object numbers of the pages, in their order.
func (pdf *writtenPDF) pages() ([]int, error) {
	catalog, err := pdf.catalog()
	if err != nil {
		return nil, err
	}

	tree, err := pdf.tokensOf(reference(valueOf(catalog, "/Pages")))
	if err != nil {
		return nil, err
	}

	numbers := references(arrayOf(tree, "/Kids"))
	for _, number := range numbers {
		page, err := pdf.tokensOf(number)
		if err != nil {
			return nil, err
		}

		if kind := valueOf(page, "/Type"); kind == nil || !kind[0].is("/Page") {
			return nil, fmt.Errorf("%w: a tree of pages with several levels", errUnexpectedPDF)
		}
	}

	return numbers, nil
}

// pdfToken is a token of an object: a name, a number, a string with its
// delimiters, a keyword, or a delimiter of an array or a dictionary.
type pdfToken struct {
	start, end int
	text       []byte
}

func (t pdfToken) is(text string) bool { return string(t.text) == text }

func (t pdfToken) hasPrefix(text string) bool { return bytes.HasPrefix(t.text, []byte(text)) }

// number returns the value of a token, 0 when it is no number.
func (t pdfToken) number() float64 {
	value, _ := strconv.ParseFloat(string(t.text), 64)
	return value
}

// tokenize returns the tokens of an object up to the keyword that ends it or
// starts its stream, and false when text ends before.
func tokenize(text []byte) (tokens []pdfToken, ended bool) {
	for i := 0; i < len(text); {
		if isSpace(text[i]) {
			i++
			continue
		}

		start := i
		i += tokenLength(text[i:])

		token := pdfToken{start: start, end: i, text: text[start:i]}
		if token.is("stream") || token.is("endobj") {
			return tokens, true
		}

		tokens = append(tokens, token)
	}

	return tokens, false
}

// tokenLength returns the length of the token text starts with.
func tokenLength(text []byte) int {
	switch text[0] {
	case '[', ']', '{', '}', ')':
		return 1
	case '(':
		return stringLength(text)
	case '<', '>':
		if len(text) > 1 && text[1] == text[0] {
			return 2
		}

		if end := bytes.IndexByte(text, '>'); end >= 0 {
			return end + 1
		}

		return len(text)
	}

	for i := 1; i < len(text); i++ {
		if isSpace(text[i]) || bytes.IndexByte([]byte("()<>[]{}/"), text[i]) >= 0 {
			return i
		}
	}

	return len(text)
}

// stringLength returns the length of the literal string text starts with,
// whose parentheses are balanced or escaped (ISO 32000-1, 7.3.4.2).
func stringLength(text []byte) int {
	depth := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}

	return len(text)
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

// valueOf returns the tokens of the value of a key of the object's own
// dictionary, or nil. An array or a dictionary keeps its delimiters.
func valueOf(tokens []pdfToken, key string) []pdfToken {
	depth := 0
	for i, t := range tokens {
		switch {
		case t.is("<<"), t.is("["):
			depth++
		case t.is(">>"), t.is("]"):
			depth--
		case depth == 1 && t.is(key):
			return value(tokens[i+1:])
		}
	}

	return nil
}

// value returns the first value of tokens: an array, a dictionary, a
// reference, or a single token.
func value(tokens []pdfToken) []pdfToken {
	depth := 0
	for i, t := range tokens {
		switch {
		case t.is("<<"), t.is("["):
			depth++
		case t.is(">>"), t.is("]"):
			depth--
		}

		if depth <= 0 {
			if i == 0 && len(tokens) > 2 && tokens[2].is("R") {
				return tokens[:3]
			}

			return tokens[:i+1]
		}
	}

	return nil
}

// arrayOf returns the tokens inside the array of a key of the object's own
// dictionary, or nil.
func arrayOf(tokens []pdfToken, key string) []pdfToken {
	array := valueOf(tokens, key)
	if len(array) < 2 || !array[0].is("[") {
		return nil
	}

	return array[1 : len(array)-1]
}

// references returns the object numbers of the references in tokens.
func references(tokens []pdfToken) []int {
	var numbers []int
	for i := 2; i < len(tokens); i++ {
		if n, err := strconv.Atoi(string(tokens[i-2].text)); err == nil && tokens[i].is("R") {
			numbers = append(numbers, n)
		}
	}

	return numbers
}

// reference returns the object number of the first reference in tokens, 0
// without any.
func reference(tokens []pdfToken) int {
	if numbers := references(tokens); len(numbers) > 0 {
		return numbers[0]
	}

	return 0
}

// join renders tokens, less the delimiters of an array.
func join(tokens []pdfToken) string {
	var text []byte
	for _, t := range tokens {
		if t.is("[") || t.is("]") {
			continue
		}

		if len(text) > 0 {
			text = append(text, ' ')
		}

		text = append(text, t.text...)
	}

	return string(text)
}
