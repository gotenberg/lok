package lok

import (
	"fmt"
	"strconv"
	"strings"
)

// maxFitToPages is the largest page count LibreOffice stores for the fit of a
// sheet, a 16-bit integer. Excel stops there too.
const maxFitToPages = 32767

// maxMargin caps the margins the preparation macro receives, in 1/100 mm. No
// page is that large, so a capped margin fails like the one it stands for, and
// two of them fit the longest page of the macro, MAX_PAGE_SIDE.
const maxMargin = 10_000_000

// pageSetupDone and pageSetupNoRoom start the report the preparation macro
// writes about the page setup.
const (
	pageSetupDone   = "ok"
	pageSetupNoRoom = "no room"

	// pageSetupNoRoomForRows starts the report about the rows to repeat.
	pageSetupNoRoomForRows = "no room for rows"

	// pageSetupKeep starts the report of a recalculation that lost results to
	// keep, and pageSetupDrop is the one of a recalculation that lost too many.
	pageSetupKeep = "keep"
	pageSetupDrop = "drop"
)

// lostResultsError indicates that LibreOffice cannot compute formulas of a
// workbook, whose stored results are lost: the document must be loaded again.
type lostResultsError struct {
	// kept lists the formulas to keep the results of in the next calculation, as
	// the macro reads them. Empty means that they are too many to calculate.
	kept string
}

func (e *lostResultsError) Error() string {
	return "stored results lost"
}

// validatePageSetup returns [ErrInvalidPageSetup] when a margin is negative,
// when a page count is out of the range LibreOffice takes, or when opts asks to
// fit sheets it also prints on a single page. It checks what
// [validateSheetSetup] does too.
func validatePageSetup(opts Options) error {
	for _, margin := range []struct {
		name  string
		value *int
	}{
		{"MarginTop", opts.MarginTop},
		{"MarginRight", opts.MarginRight},
		{"MarginBottom", opts.MarginBottom},
		{"MarginLeft", opts.MarginLeft},
	} {
		if margin.value != nil && *margin.value < 0 {
			return fmt.Errorf("%w: %s is %d, want 0 or more", ErrInvalidPageSetup, margin.name, *margin.value)
		}
	}

	for _, count := range []struct {
		name  string
		value *int
	}{
		{"FitToPagesWide", opts.FitToPagesWide},
		{"FitToPagesTall", opts.FitToPagesTall},
	} {
		if count.value == nil {
			continue
		}

		if *count.value < 1 || *count.value > maxFitToPages {
			return fmt.Errorf("%w: %s is %d, want 1 to %d", ErrInvalidPageSetup, count.name, *count.value, maxFitToPages)
		}

		if opts.SinglePageSheets {
			return fmt.Errorf("%w: %s and SinglePageSheets exclude each other", ErrInvalidPageSetup, count.name)
		}
	}

	return validateSheetSetup(opts)
}

// marginsParameter renders the margins of opts as the "top,right,bottom,left"
// the preparation macro reads, an unset one empty. It returns an empty string
// when none is set.
func marginsParameter(opts Options) string {
	margins := []*int{opts.MarginTop, opts.MarginRight, opts.MarginBottom, opts.MarginLeft}
	parts := make([]string, len(margins))
	set := false

	for i, margin := range margins {
		if margin != nil {
			parts[i] = strconv.Itoa(min(*margin, maxMargin))
			set = true
		}
	}

	if !set {
		return ""
	}

	return strings.Join(parts, ",")
}

// fitToPagesParameter renders the page counts of opts as the "wide,tall" the
// preparation macro reads, 0 for an unset one. It returns an empty string when
// none is set.
func fitToPagesParameter(opts Options) string {
	if opts.FitToPagesWide == nil && opts.FitToPagesTall == nil {
		return ""
	}

	var wide, tall int
	if opts.FitToPagesWide != nil {
		wide = *opts.FitToPagesWide
	}

	if opts.FitToPagesTall != nil {
		tall = *opts.FitToPagesTall
	}

	return fmt.Sprintf("%d,%d", wide, tall)
}

// pageSetup is what the preparation macro tells of the pages of a spreadsheet.
type pageSetup struct {
	// sheetPages lists the 1-based numbers of the sheets to print on a page of
	// their own.
	sheetPages []int

	// pages is the page count of an ordinary export, 0 when it was not asked.
	pages int
}

// readPageSetupReport reads the report of the preparation macro: what
// [pageSetupError] takes, [pageSetup.sheetPages] and [pageSetup.pages], a line
// each.
func readPageSetupReport(report string) (pageSetup, error) {
	lines := append(strings.Split(report, "\n"), "", "")

	err := pageSetupError(lines[0])
	if err != nil {
		return pageSetup{}, err
	}

	var setup pageSetup
	for i, field := range append([]string{lines[2]}, strings.Split(lines[1], ",")...) {
		if field == "" {
			continue
		}

		n, err := strconv.Atoi(field)
		if err != nil {
			return pageSetup{}, fmt.Errorf("%w: reading the page setup report: %w", ErrSaveFailed, err)
		}

		if i == 0 {
			setup.pages = n
		} else {
			setup.sheetPages = append(setup.sheetPages, n)
		}
	}

	return setup, nil
}

// pageSetupError turns the report of the preparation macro into an error:
// [ErrMarginsTooLarge] when the margins leave no room on a page,
// [ErrRepeatRowsTooLarge] when the rows to repeat leave none,
// [lostResultsError] when a recalculation lost results, and
// [ErrSaveFailed] when the macro stopped before the end, as LibreOfficeKit
// reports a macro that fails as a success.
func pageSetupError(report string) error {
	if report == pageSetupDone {
		return nil
	}

	if report == pageSetupDrop {
		return &lostResultsError{}
	}

	if kept, ok := strings.CutPrefix(report, pageSetupKeep+"\t"); ok {
		return &lostResultsError{kept: kept}
	}

	if sheet, ok := strings.CutPrefix(report, pageSetupNoRoomForRows+"\t"); ok {
		return fmt.Errorf("%w: sheet %q", ErrRepeatRowsTooLarge, sheet)
	}

	fields := strings.Split(report, "\t")
	if len(fields) != 5 || fields[0] != pageSetupNoRoom {
		return fmt.Errorf("%w: LibreOffice did not finish setting the pages up", ErrSaveFailed)
	}

	millimeters := make([]int, 4)
	for i, field := range fields[1:] {
		length, err := strconv.Atoi(field)
		if err != nil {
			return fmt.Errorf("%w: reading the page setup report: %w", ErrSaveFailed, err)
		}

		millimeters[i] = max(length, 0) / 100
	}

	return fmt.Errorf("%w: a page of %d x %d mm keeps %d mm across and %d mm down",
		ErrMarginsTooLarge, millimeters[0], millimeters[1], millimeters[2], millimeters[3])
}
