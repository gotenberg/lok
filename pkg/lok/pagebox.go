package lok

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
)

// maxPageSide is the longest side of a PDF page, in units of the page
// (ISO 32000-1, Annex C.2), and maxPageMillimeters the same in 1/100 mm.
const (
	maxPageSide        = 14400
	maxPageMillimeters = 508000
)

const (
	// xrefEntrySize is the size of an entry of a cross-reference table
	// (ISO 32000-1, 7.5.4).
	xrefEntrySize = 20

	// pageHeadSize holds the dictionary LibreOffice starts a page object with.
	pageHeadSize = 1024
)

var errUnexpectedPDF = errors.New("unexpected PDF structure")

var (
	startXrefPattern = regexp.MustCompile(`startxref\s+(\d+)\s+%%EOF\s*$`)
	xrefHeadPattern  = regexp.MustCompile(`^xref\s+0 (\d+)\s`)
	pageHeadPattern  = regexp.MustCompile(`^\d+ 0 obj\s*<</Type/Page/`)
	mediaBoxPattern  = regexp.MustCompile(`/MediaBox\[0 0 ([\d.]+) ([\d.]+)\]`)
	userUnitPattern  = regexp.MustCompile(`/UserUnit ([\d.]+)`)
)

// pageMargins are margins to add around a page, in points.
type pageMargins struct {
	top, right, bottom, left float64
}

// singlePageMargins returns the margins of opts, an unset one being 0. It
// returns [ErrMarginsTooLarge] when they alone take the largest page.
func singlePageMargins(opts Options) (pageMargins, error) {
	length := func(margin *int) int {
		if margin == nil {
			return 0
		}

		return min(*margin, maxMargin)
	}

	top, right, bottom, left := length(opts.MarginTop), length(opts.MarginRight), length(opts.MarginBottom), length(opts.MarginLeft)
	if left+right >= maxPageMillimeters || top+bottom >= maxPageMillimeters {
		return pageMargins{}, fmt.Errorf("%w: the longest side of a page is %d mm", ErrMarginsTooLarge, maxPageMillimeters/100)
	}

	points := func(length int) float64 { return float64(length) * 72 / 2540 }

	return pageMargins{top: points(top), right: points(right), bottom: points(bottom), left: points(left)}, nil
}

// edit replaces size bytes at offset by text.
type edit struct {
	offset, size int64
	text         []byte
}

// growPages adds margins around the pages of the PDF LibreOffice wrote at path.
// Only the boxes of the pages change: the content, the links and the
// destinations keep their coordinates, and the origin moves inside the page.
//
// LibreOffice's SinglePageSheets export draws a sheet from the corner of a page
// of its size and takes no margins, and a page style of that size does not
// replace it: Calc prints no more than 1,022 rows on a page.
//
// It reads the page objects through the cross-reference table, both of which
// LibreOffice writes uncompressed, and fails on any other structure.
func growPages(path string, margins pageMargins) (err error) {
	src, err := os.Open(path) //nolint:gosec // the file the export just wrote.
	if err != nil {
		return fmt.Errorf("open the PDF: %w", err)
	}
	defer src.Close()

	info, err := src.Stat()
	if err != nil {
		return fmt.Errorf("stat the PDF: %w", err)
	}

	edits, err := growthEdits(src, info.Size(), margins)
	if err != nil {
		return err
	}

	dst, err := os.CreateTemp(filepath.Dir(path), "margins-*.pdf")
	if err != nil {
		return fmt.Errorf("create the PDF with margins: %w", err)
	}

	defer func() {
		if err != nil {
			_ = dst.Close()
			_ = os.Remove(dst.Name()) //nolint:gosec // dst is from os.CreateTemp.
		}
	}()

	var at int64
	for _, e := range edits {
		_, err = io.Copy(dst, io.NewSectionReader(src, at, e.offset-at))
		if err != nil {
			return fmt.Errorf("copy the PDF: %w", err)
		}

		_, err = dst.Write(e.text)
		if err != nil {
			return fmt.Errorf("write the PDF: %w", err)
		}

		at = e.offset + e.size
	}

	err = dst.Chmod(info.Mode().Perm())
	if err != nil {
		return fmt.Errorf("set the mode of the PDF: %w", err)
	}

	err = dst.Close()
	if err != nil {
		return fmt.Errorf("close the PDF: %w", err)
	}

	err = os.Rename(dst.Name(), path) //nolint:gosec // dst is from os.CreateTemp.
	if err != nil {
		return fmt.Errorf("replace the PDF: %w", err)
	}

	return nil
}

// growthEdits returns the edits that add margins around the pages of the PDF of
// size bytes, in the order of the file: the box of each page, then the
// cross-reference table and the end of the file, whose offsets follow.
func growthEdits(src io.ReaderAt, size int64, margins pageMargins) ([]edit, error) {
	tail, err := readAt(src, max(0, size-64), 64)
	if err != nil {
		return nil, err
	}

	match := startXrefPattern.FindSubmatch(tail)
	if match == nil {
		return nil, fmt.Errorf("%w: no startxref", errUnexpectedPDF)
	}

	xref, err := strconv.ParseInt(string(match[1]), 10, 64)
	if err != nil || xref >= size {
		return nil, fmt.Errorf("%w: startxref %s", errUnexpectedPDF, match[1])
	}

	end, err := readAt(src, xref, size-xref)
	if err != nil {
		return nil, err
	}

	table := xrefHeadPattern.FindSubmatchIndex(end)
	if table == nil {
		return nil, fmt.Errorf("%w: no cross-reference table", errUnexpectedPDF)
	}

	count, err := strconv.Atoi(string(end[table[2]:table[3]]))
	if err != nil || count > (len(end)-table[1])/xrefEntrySize {
		return nil, fmt.Errorf("%w: a cross-reference table of %s entries", errUnexpectedPDF, end[table[2]:table[3]])
	}

	entries := end[table[1] : table[1]+count*xrefEntrySize]
	offsets := make([]int64, count)

	var edits []edit
	for i := range offsets {
		entry := entries[i*xrefEntrySize : (i+1)*xrefEntrySize]
		if entry[17] != 'n' {
			continue
		}

		offsets[i], err = strconv.ParseInt(string(entry[:10]), 10, 64)
		if err != nil || offsets[i] >= xref {
			return nil, fmt.Errorf("%w: entry %d of the cross-reference table", errUnexpectedPDF, i)
		}

		e, isPage, err := growthEdit(src, offsets[i], xref, margins)
		if err != nil {
			return nil, err
		}

		if isPage {
			edits = append(edits, e)
		}
	}

	if len(edits) == 0 {
		return nil, fmt.Errorf("%w: no page", errUnexpectedPDF)
	}

	// The table lists the objects by number, not by place.
	slices.SortFunc(edits, func(a, b edit) int { return cmp.Compare(a.offset, b.offset) })

	// moved returns where what was at offset goes.
	growth := make([]int64, len(edits)+1)
	for i, e := range edits {
		growth[i+1] = growth[i] + int64(len(e.text)) - e.size
	}

	moved := func(offset int64) int64 {
		before, _ := slices.BinarySearchFunc(edits, offset, func(e edit, offset int64) int { return cmp.Compare(e.offset, offset) })
		return offset + growth[before]
	}

	for i, offset := range offsets {
		if offset > 0 {
			copy(entries[i*xrefEntrySize:], fmt.Sprintf("%010d", moved(offset)))
		}
	}

	end = end[:bytes.LastIndex(end, []byte("startxref"))]
	end = fmt.Appendf(end, "startxref\n%d\n%%%%EOF\n", moved(xref))

	return append(edits, edit{offset: xref, size: size - xref, text: end}), nil
}

// growthEdit returns the edit that adds margins to the box of the page object
// at offset, and false for another object. The object ends before limit.
func growthEdit(src io.ReaderAt, offset, limit int64, margins pageMargins) (edit, bool, error) {
	// Most objects are no page: their first bytes tell.
	head, err := readAt(src, offset, min(40, limit-offset))
	if err != nil {
		return edit{}, false, err
	}

	if !pageHeadPattern.Match(head) {
		return edit{}, false, nil
	}

	head, err = readAt(src, offset, min(pageHeadSize, limit-offset))
	if err != nil {
		return edit{}, false, err
	}

	head, _, _ = bytes.Cut(head, []byte("endobj"))

	box := mediaBoxPattern.FindSubmatchIndex(head)
	if box == nil {
		return edit{}, false, fmt.Errorf("%w: a page without its size", errUnexpectedPDF)
	}

	width, errWidth := strconv.ParseFloat(string(head[box[2]:box[3]]), 64)
	height, errHeight := strconv.ParseFloat(string(head[box[4]:box[5]]), 64)

	// A page too long for the units of a PDF counts in larger ones.
	unit := 1.0

	var errUnit error
	if match := userUnitPattern.FindSubmatch(head); match != nil {
		unit, errUnit = strconv.ParseFloat(string(match[1]), 64)
	}

	err = errors.Join(errWidth, errHeight, errUnit)
	if err != nil {
		return edit{}, false, fmt.Errorf("%w: the size of a page: %w", errUnexpectedPDF, err)
	}

	if unit < 1 {
		return edit{}, false, fmt.Errorf("%w: a page in units of %v", errUnexpectedPDF, unit)
	}

	left, right := fitMargins(margins.left/unit, margins.right/unit, width)
	bottom, top := fitMargins(margins.bottom/unit, margins.top/unit, height)

	return edit{
		offset: offset + int64(box[0]),
		size:   int64(box[1] - box[0]),
		text:   fmt.Appendf(nil, "/MediaBox[%s %s %s %s]", number(-left), number(-bottom), number(width+right), number(height+top)),
	}, true, nil
}

// fitMargins shrinks the margins before and after a side of length, so that the
// page keeps to the longest side a PDF page can have.
func fitMargins(before, after, length float64) (float64, float64) {
	room := max(0, maxPageSide-length)
	if before+after <= room {
		return before, after
	}

	scale := room / (before + after)

	return before * scale, after * scale
}

// number renders v as a PDF number, to a hundred-thousandth of a unit.
func number(v float64) string {
	return strconv.FormatFloat(math.Round(v*1e5)/1e5, 'f', -1, 64)
}

func readAt(src io.ReaderAt, offset, size int64) ([]byte, error) {
	buf := make([]byte, size)

	n, err := src.ReadAt(buf, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("read the PDF: %w", err)
	}

	return buf[:n], nil
}
