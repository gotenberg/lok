package lok

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Convert loads a document, applies [Options], and exports to PDF. The office
// must be initialized via [Init]. The caller is responsible for serializing
// calls to Convert if needed (e.g., via an external queue or supervisor).
//
// Convert loads the document with the password and macro settings, then
// prepares it through a Basic macro, because LibreOfficeKit cannot change a
// document through a UNO dispatch in headless mode: it hides tracked changes
// unless [Options.ShowTrackedChanges] is set, and applies page geometry
// (landscape, paper format and size, then margins, then fit to pages), index
// refresh and the Calc header suppression when requested. It exports to PDF
// with the filter options built from opts.
//
// It rejects an invalid [Options.Locale] with [ErrInvalidLocale], and margins
// or a fit out of range with [ErrInvalidPageSetup], before loading. Margins
// that leave no room on a page fail with [ErrMarginsTooLarge]. A conversion
// without a locale is not affected by an earlier one that set it. See
// [Office.LoadDocumentWithOptions].
//
// A .csv input (any case) loads with [DefaultCSVFilterOptions] when
// [Options.FilterOptions] is empty. Other formats get no filter options by
// default: the Writer text filter would read the CSV token as an encoding name.
//
// The returned [Report] lists the font families the document asks for that
// LibreOffice drew with another font, and the pages [Options.PageRanges]
// numbers.
//
// Its working files go beside outputPath, and it removes them when it returns:
// a process killed during the export leaves none outside that directory.
func Convert(office *Office, inputPath, outputPath string, opts Options) (Report, error) {
	outputDir := filepath.Dir(outputPath)

	// SinglePageSheets starts each sheet's single page at the workbook's saved
	// scroll position, truncating everything above and to the left of it. Load
	// a copy with that position reset to the top-left cell instead.
	// See https://github.com/gotenberg/gotenberg/issues/1222.
	if opts.SinglePageSheets {
		sanitized := resetCalcScrollPosition(inputPath, outputDir)
		if sanitized != inputPath {
			defer func() { _ = os.Remove(sanitized) }()
			inputPath = sanitized
		}
	}

	doc, done, err := open(office, inputPath, opts)
	if err != nil {
		return Report{}, err
	}

	defer done()

	filterOptions := BuildFilterOptions(opts)

	fontsMissing, err := office.exportTrackingFonts(outputDir, func() error {
		return doc.SaveAs(outputPath, "pdf", filterOptions)
	})
	if err != nil {
		return Report{}, err
	}

	if marginsAroundSheets(doc, opts) {
		margins, err := singlePageMargins(opts)
		if err != nil {
			return Report{}, err
		}

		err = growPages(outputPath, margins)
		if err != nil {
			return Report{}, fmt.Errorf("%w: adding the margins: %w", ErrSaveFailed, err)
		}
	}

	report := pageReport(doc, opts)
	report.FontsMissing = fontsMissing

	return report, nil
}

// CountPages loads and prepares a document as [Convert] does, and returns the
// [Report.PageCount] and [Report.HiddenSlides] an export would report,
// without exporting it. A caller can then split a long document into several
// exports, each with its own [Options.PageRanges], so that LibreOffice holds
// the pictures of one part at a time.
func CountPages(office *Office, inputPath string, opts Options) (Report, error) {
	doc, done, err := open(office, inputPath, opts)
	if err != nil {
		return Report{}, err
	}

	defer done()

	return pageReport(doc, opts), nil
}

// open loads a document with the load options and password of opts, then
// prepares it through a Basic macro. The caller calls done when it no longer
// needs the document.
func open(office *Office, inputPath string, opts Options) (doc *Document, done func(), err error) {
	if err := ValidateLocale(opts.Locale); err != nil {
		return nil, nil, err
	}

	if err := validatePageSetup(opts); err != nil {
		return nil, nil, err
	}

	if opts.FilterOptions == "" && strings.EqualFold(filepath.Ext(inputPath), ".csv") {
		opts.FilterOptions = DefaultCSVFilterOptions
	}

	restoreMode := withoutWritePermission(inputPath)

	doc, err = office.LoadDocumentWithPassword(inputPath, BuildLoadOptions(opts), opts.Password)
	if err != nil {
		restoreMode()
		return nil, nil, err
	}

	done = func() {
		doc.Close()
		restoreMode()
	}

	margins := marginsParameter(opts)
	if marginsAroundSheets(doc, opts) {
		// Convert adds them to the exported pages. Those that cannot fit fail
		// now rather than after the export.
		_, err = singlePageMargins(opts)
		if err != nil {
			done()
			return nil, nil, err
		}

		margins = ""
	}

	// The macro always runs: hiding tracked changes is the default.
	g := resolveGeometry(opts)
	err = office.prepareDocument(preparation{
		landscape:         g.landscape,
		width:             g.width,
		height:            g.height,
		updateIndexes:     opts.UpdateIndexes,
		disableCalcHeader: opts.DisableCalcHeader,
		showChanges:       opts.ShowTrackedChanges,
		margins:           margins,
		fitToPages:        fitToPagesParameter(opts),
	})
	if err != nil {
		done()
		return nil, nil, err
	}

	return doc, done, nil
}

// marginsAroundSheets reports whether doc is a spreadsheet to print with margins
// and a single page a sheet.
func marginsAroundSheets(doc *Document, opts Options) bool {
	return opts.SinglePageSheets && doc.Type() == SpreadsheetDocument && marginsParameter(opts) != ""
}

// pageReport fills the page fields of a [Report]. LibreOfficeKit's count is
// the export's once the document is prepared: the page setup the macro
// applies may change it.
func pageReport(doc *Document, opts Options) Report {
	var report Report

	count, hidden := doc.pages()
	switch doc.Type() {
	case SpreadsheetDocument:
	case TextDocument:
		// With SkipEmptyPages, the export numbers only the pages it keeps,
		// and LibreOfficeKit counts the blank ones it leaves out.
		if !opts.SkipEmptyPages {
			report.PageCount = count
		}
	case PresentationDocument, DrawingDocument:
		report.PageCount = count
		report.HiddenSlides = hidden
	}

	return report
}

// Report describes what LibreOffice noticed while converting a document.
type Report struct {
	// FontsMissing lists, sorted, the font families the document asks for
	// that LibreOffice did not have and drew with another font. A family
	// drawn with its metric-compatible replacement, such as Carlito for
	// Calibri, is not listed: the layout stays the same. An entry may be a
	// ";"-separated list when the document names one, such as "Batang;바탕".
	FontsMissing []string

	// PageCount is the number of pages [Options.PageRanges] numbers: the
	// pages of a text document, or the slides or drawing pages, hidden slides
	// included. It is 0 when LibreOffice does not tell it: for a spreadsheet,
	// and for a text document exported with [Options.SkipEmptyPages], which
	// numbers only the pages it keeps.
	PageCount int

	// HiddenSlides lists, in order, the 1-based numbers of the hidden slides
	// of a presentation. The export leaves them out unless
	// [Options.ExportHiddenSlides], and fails when [Options.PageRanges]
	// selects only hidden slides.
	HiddenSlides []int
}

// withoutWritePermission removes the write permission of the file at path and
// returns the function that gives it back. LibreOfficeKit's load options have
// no ReadOnly property: LibreOffice opens a file it cannot write read-only, as
// soffice --convert-to does, and a document it opens for editing can export
// wrongly. Writer leaves the clip of a table row active after a content
// control's form field, hiding the text of the rows below it.
// See https://github.com/gotenberg/gotenberg/issues/1770.
//
// It changes nothing when the file has no write permission or cannot be
// changed; the load then goes on with the file as it is. Write permission does
// not bind root, which LibreOffice still opens the file for editing as.
func withoutWritePermission(path string) (restore func()) {
	info, err := os.Stat(path)
	if err != nil {
		return func() {}
	}

	mode := info.Mode().Perm()
	if mode&0o222 == 0 {
		return func() {}
	}

	if err := os.Chmod(path, mode&^0o222); err != nil {
		return func() {}
	}

	return func() { _ = os.Chmod(path, mode) }
}
