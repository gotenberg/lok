package lok

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/lok/pkg/lok/internal/charset"
)

// maxCSVColumns is the number of columns of a LibreOffice sheet.
const maxCSVColumns = 16384

// maxCSVSeparators bounds [Options.CSVSeparators].
const maxCSVSeparators = 8

// The field separators of a .csv and a .tsv input without
// [Options.CSVSeparators].
const (
	defaultCSVSeparators = ",;\t"
	defaultTSVSeparators = "\t"
)

// isCSV reports whether [Convert] reads the file at path as a CSV: a .csv or a
// .tsv file, in any case.
func isCSV(path string) bool {
	ext := filepath.Ext(path)

	return strings.EqualFold(ext, ".csv") || strings.EqualFold(ext, ".tsv")
}

// validateCSVOptions returns [ErrInvalidCSVOptions] when
// [Options.CSVSeparators] holds a character that cannot separate fields, or
// when the CSV options come with [Options.FilterOptions], which replaces them.
func validateCSVOptions(opts Options) error {
	if opts.FilterOptions != "" && (opts.CSVSeparators != "" || opts.CSVAsText) {
		return fmt.Errorf("%w: FilterOptions excludes CSVSeparators and CSVAsText", ErrInvalidCSVOptions)
	}

	if count := utf8.RuneCountInString(opts.CSVSeparators); count > maxCSVSeparators {
		return fmt.Errorf("%w: %d separators, want at most %d", ErrInvalidCSVOptions, count, maxCSVSeparators)
	}

	for _, r := range opts.CSVSeparators {
		// LibreOffice compares UTF-16 units, so it finds no character above
		// U+FFFF, and reads a NUL as the end of the separators.
		if r == '"' || r == '\n' || r == '\r' || r == 0 || r == utf8.RuneError || r > 0xFFFF {
			return fmt.Errorf("%w: %q cannot separate fields", ErrInvalidCSVOptions, r)
		}
	}

	return nil
}

// sepPrefix opens the line in which a CSV names its separator.
const sepPrefix = "sep="

// maxSepLine is the length of the longest such line in characters, with its
// quotes and the start of its line end.
const maxSepLine = len(sepPrefix) + 4

// statedSeparator returns the separator that the first line of text names, 0
// when it names none.
//
// Excel reads a first line "sep=;" as the separator of the file and does not
// show it: exports write it for the readers whose list separator is not
// theirs. The line holds one character after the equals sign and nothing else,
// in quotes or not, sep in any case. A letter or a digit there is a value
// ("sep=1"), and so is a longer line ("sep=;x"): both print.
func statedSeparator(text string) rune {
	line := text
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		line = text[:i]
	}

	if n := len(line); n > 1 && line[0] == '"' && line[n-1] == '"' {
		line = line[1 : n-1]
	}

	if len(line) <= len(sepPrefix) || !strings.EqualFold(line[:len(sepPrefix)], sepPrefix) {
		return 0
	}

	r, size := utf8.DecodeRuneInString(line[len(sepPrefix):])
	if len(sepPrefix)+size != len(line) || r == '"' || r == utf8.RuneError ||
		unicode.IsLetter(r) || unicode.IsDigit(r) || (unicode.IsControl(r) && r != '\t') {
		return 0
	}

	return r
}

// csvFilterOptions returns the import filter token of a CSV with the encoding
// c, whose first line states a separator unless stated is 0. See
// [DefaultCSVFilterOptions] for its positions.
func csvFilterOptions(opts Options, path string, c charset.Charset, stated rune) string {
	firstRow := "1"
	if stated != 0 {
		firstRow = "2"
	}

	separators := opts.CSVSeparators

	// LibreOffice finds no separator above U+FFFF: see [validateCSVOptions].
	if separators == "" && stated != 0 && stated <= 0xFFFF {
		separators = string(stated)
	}

	if separators == "" {
		separators = defaultCSVSeparators
		if strings.EqualFold(filepath.Ext(path), ".tsv") {
			separators = defaultTSVSeparators
		}
	}

	codes := make([]string, 0, maxCSVSeparators)
	for _, r := range separators {
		codes = append(codes, strconv.Itoa(int(r)))
	}

	formats := ""
	if opts.CSVAsText {
		formats = textColumns()
	}

	return strings.Join([]string{strings.Join(codes, "/"), "34", csvCharset(c), firstRow, formats, "0", "false", "true", "true", "false"}, ",")
}

// textColumns returns the cell formats that import every column as text, format
// 2. LibreOffice detects the values of a column the list lacks, so it names all
// the columns a sheet can have.
func textColumns() string {
	var b strings.Builder
	for column := 1; column <= maxCSVColumns; column++ {
		if column > 1 {
			b.WriteByte('/')
		}

		b.WriteString(strconv.Itoa(column))
		b.WriteString("/2")
	}

	return b.String()
}

// csvCharset returns the character set of the import filter token for c: the
// rtl_TextEncoding number LibreOffice gives it, or its DETECT keyword, which
// guesses, when c is unknown.
func csvCharset(c charset.Charset) string {
	switch c {
	case charset.UTF16:
		return "65535"
	case charset.Windows874:
		return "32"
	case charset.Windows932:
		return "60"
	case charset.Windows949:
		return "62"
	case charset.Windows950:
		return "63"
	case charset.GB18030:
		return "85"
	case charset.Windows1250:
		return "33"
	case charset.Windows1251:
		return "34"
	case charset.Windows1252:
		return "1"
	case charset.Windows1253:
		return "35"
	case charset.Windows1254:
		return "36"
	case charset.Windows1255:
		return "37"
	case charset.Windows1256:
		return "38"
	case charset.Windows1257:
		return "39"
	case charset.Windows1258:
		return "40"
	case charset.Unknown:
		return "DETECT"
	case charset.ASCII, charset.UTF8, charset.UTF8BOM, charset.Binary:
		return "76"
	default:
		return "76"
	}
}

// readText prepares the load of a .csv, .tsv or .txt input in its own encoding.
// It returns the path to load, opts with the import filter options of a CSV,
// and the function that removes the file it wrote in dir, if any. Other inputs,
// and the ones with [Options.FilterOptions], go through unchanged.
//
// LibreOffice takes no encoding for a .txt file: it guesses one from the start
// of the file, and is often wrong. It reads a byte order mark right, so the
// text goes to a UTF-8 copy that has one. When the encoding is unknown, the
// guess stays.
func readText(inputPath, dir string, opts Options) (path string, _ Options, remove func(), err error) {
	csv := isCSV(inputPath)
	if opts.FilterOptions != "" || (!csv && !strings.EqualFold(filepath.Ext(inputPath), ".txt")) {
		return inputPath, opts, func() {}, nil
	}

	in, err := os.Open(inputPath)
	if err != nil {
		return "", opts, nil, fmt.Errorf("%w: %w", ErrLoadFailed, err)
	}

	defer in.Close()

	detected, err := charset.Detect(in, opts.Locale)
	if err != nil {
		return "", opts, nil, fmt.Errorf("%w: %w", ErrLoadFailed, err)
	}

	if csv {
		// Four bytes hold a character of any encoding, and a byte order mark.
		head := make([]byte, 4*(maxSepLine+1))

		n, err := in.ReadAt(head, 0)
		if err != nil && !errors.Is(err, io.EOF) {
			return "", opts, nil, fmt.Errorf("%w: %w", ErrLoadFailed, err)
		}

		opts.FilterOptions = csvFilterOptions(opts, inputPath, detected, statedSeparator(charset.Head(head[:n], detected)))

		return inputPath, opts, func() {}, nil
	}

	if !detected.Convertible() {
		return inputPath, opts, func() {}, nil
	}

	if _, err = in.Seek(0, io.SeekStart); err != nil {
		return "", opts, nil, fmt.Errorf("%w: %w", ErrLoadFailed, err)
	}

	path, err = writeText(in, dir, detected)
	if err != nil {
		return "", opts, nil, fmt.Errorf("%w: copying the text as UTF-8: %w", ErrSaveFailed, err)
	}

	return path, opts, func() { _ = os.Remove(path) }, nil
}

// writeText writes the text of in, which has the encoding c, to a UTF-8 file of
// dir with a byte order mark, and returns its path.
func writeText(in io.Reader, dir string, c charset.Charset) (path string, err error) {
	out, err := os.CreateTemp(dir, "lok-text-*.txt")
	if err != nil {
		return "", err
	}

	defer func() {
		closeErr := out.Close()
		if err == nil {
			err = closeErr
		}

		if err != nil {
			_ = os.Remove(out.Name())
		}
	}()

	return out.Name(), charset.WriteUTF8(out, in, c)
}
