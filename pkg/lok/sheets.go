package lok

import (
	"fmt"
	"strings"
)

// sheet is a sheet of a spreadsheet.
type sheet struct {
	name   string
	hidden bool
}

// What the preparation macro does with a sheet.
const (
	// sheetLeftOut leaves the sheet out.
	sheetLeftOut = "0"

	// sheetKept prints what the workbook prints of the sheet.
	sheetKept = "1"

	// sheetPrinted prints the sheet even when it is hidden: its print range,
	// or all of it without one.
	sheetPrinted = "2"
)

// sheetsParameter returns what the preparation macro does with each of sheets,
// in their order and separated by commas, or an empty string when the export
// prints what opts asks for without the macro. It returns [ErrUnknownSheet]
// when opts selects a sheet that is not there.
func sheetsParameter(sheets []sheet, opts Options) (string, error) {
	if len(sheets) == 0 {
		return "", nil
	}

	uses := make([]string, len(sheets))
	selected := len(opts.Sheets) > 0 || len(opts.SheetNumbers) > 0
	needed := selected || opts.SinglePageSheets

	for i, s := range sheets {
		switch {
		case selected:
			uses[i] = sheetLeftOut
		case !s.hidden:
			uses[i] = sheetKept
		case opts.ExportHiddenSheets:
			uses[i], needed = sheetPrinted, true
		default:
			uses[i], needed = sheetLeftOut, true
		}
	}

	indexes := make(map[string]int, len(sheets))
	for i, s := range sheets {
		indexes[s.name] = i
	}

	for _, name := range opts.Sheets {
		i, ok := indexes[name]
		if !ok {
			return "", fmt.Errorf("%w: the workbook has no sheet named %q", ErrUnknownSheet, name)
		}

		uses[i] = sheetPrinted
	}

	for _, n := range opts.SheetNumbers {
		if n < 1 || n > len(sheets) {
			return "", fmt.Errorf("%w: the workbook has no sheet %d: it has %d", ErrUnknownSheet, n, len(sheets))
		}

		uses[n-1] = sheetPrinted
	}

	if !needed {
		return "", nil
	}

	return strings.Join(uses, ","), nil
}

// withSheetPages returns the options that export sheets on a page of their own,
// and the 1-based numbers of the pages to keep then: LibreOffice's
// SinglePageSheets export has one page for each sheet, hidden or empty. pages are
// those to print, of which [Options.PageRanges] keeps some. Without any page to
// print, an ordinary export prints one blank page.
//
// It fails with [ErrSaveFailed], as LibreOffice does on ordinary pages, when the
// range selects no page or is not one, and when it repeats a page.
func withSheetPages(opts Options, pages []int) (Options, []int, error) {
	if len(pages) == 0 {
		opts.SinglePageSheets = false
		return opts, nil, nil
	}

	if opts.PageRanges != "" {
		selected, ok := selectedPages(opts.PageRanges, len(pages))
		if !ok || len(selected) == 0 {
			return Options{}, nil, fmt.Errorf("%w: the page ranges %q select none of the %d sheets to print", ErrSaveFailed, opts.PageRanges, len(pages))
		}

		if hasRepeat(selected) {
			return Options{}, nil, fmt.Errorf("%w: the page ranges %q repeat a sheet, which prints on a single page once", ErrSaveFailed, opts.PageRanges)
		}

		kept := make([]int, len(selected))
		for i, page := range selected {
			kept[i] = pages[page-1]
		}

		opts.PageRanges = ""
		pages = kept
	}

	opts.InitialPage = openingPage(opts.InitialPage, pages)

	return opts, pages, nil
}
