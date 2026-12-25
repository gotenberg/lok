package lok

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
)

// maxPageSide is the longest side of a PDF page, in units of the page
// (ISO 32000-1, Annex C.2), and maxPageMillimeters the same in 1/100 mm.
const (
	maxPageSide        = 14400
	maxPageMillimeters = 508000
)

// pageHeadSize holds the dictionary LibreOffice starts a page object with.
const pageHeadSize = 1024

var (
	pageHeadPattern = regexp.MustCompile(`^\d+ 0 obj\s*<</Type/Page/`)
	mediaBoxPattern = regexp.MustCompile(`/MediaBox\[0 0 ([\d.]+) ([\d.]+)\]`)
	userUnitPattern = regexp.MustCompile(`/UserUnit ([\d.]+)`)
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

// growPages adds margins around the pages of the PDF LibreOffice wrote at path.
// Only the boxes of the pages change: the content, the links and the
// destinations keep their coordinates, and the origin moves inside the page.
//
// LibreOffice's SinglePageSheets export draws a sheet from the corner of a page
// of its size and takes no margins, and a page style of that size does not
// replace it: Calc prints no more than 1,022 rows on a page.
func growPages(path string, margins pageMargins) error {
	return rewritePDF(path, func(pdf *writtenPDF) (revision, error) {
		var edits []edit
		for _, offset := range pdf.offsets {
			if offset == 0 {
				continue
			}

			e, isPage, err := growthEdit(pdf.src, offset, pdf.xref, margins)
			if err != nil {
				return revision{}, err
			}

			if isPage {
				edits = append(edits, e)
			}
		}

		if len(edits) == 0 {
			return revision{}, fmt.Errorf("%w: no page", errUnexpectedPDF)
		}

		return revision{edits: edits}, nil
	})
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
	// Adding 0 turns a negative zero into 0.
	return strconv.FormatFloat(math.Round(v*1e5)/1e5+0, 'f', -1, 64)
}
