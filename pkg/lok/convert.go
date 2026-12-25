package lok

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Convert loads a document, applies [Options], and exports to PDF. The office
// must be initialized via [Init]. The caller is responsible for serializing
// calls to Convert if needed (e.g., via an external queue or supervisor).
//
// Convert loads the document with the password and macro settings, then
// prepares it through a Basic macro, because LibreOfficeKit cannot change a
// document through a UNO dispatch in headless mode: it hides tracked changes
// unless [Options.ShowTrackedChanges] is set, and applies page geometry
// (landscape, paper format and size, then margins, then fit to pages), the
// choice of the sheets, index refresh and the Calc header suppression when
// requested. It exports to PDF with the filter options built from opts. The
// pages of a presentation or a drawing scale down to their paper in that PDF,
// and the links to a page or a sheet that is left out lead nowhere, as those to a
// place the document does not have.
//
// LibreOffice resolves the relative links of a document against its folder.
// Convert makes them relative again, to the PDF, and the links to a file of that
// folder with them. Other absolute links stay as they are.
//
// It rejects an invalid [Options.Locale] with [ErrInvalidLocale], CSV options
// that do not hold with [ErrInvalidCSVOptions], and margins, a fit or a number
// of rows to repeat out of range with [ErrInvalidPageSetup], before loading.
// Margins that leave no room on a page fail with [ErrMarginsTooLarge], rows to
// repeat with [ErrRepeatRowsTooLarge], and a sheet the workbook does not have
// with [ErrUnknownSheet]. A conversion without a locale is not affected by an
// earlier one that set it. See [Office.LoadDocumentWithOptions].
//
// A .csv, .tsv or .txt input (any case) loads in the encoding of its byte order
// mark, else in UTF-8 when the whole text is valid, else in the code page of
// [Options.Locale] when that is not Windows-1252, else in Windows-1252 when the
// text looks Western, else in the one LibreOffice guesses. A .csv or a .tsv
// loads with the filter options of [Options.CSVSeparators] and
// [Options.CSVAsText], see [DefaultCSVFilterOptions]. A non-empty
// [Options.FilterOptions] replaces all of this.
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

	doc, err := open(office, inputPath, outputDir, opts)
	if err != nil {
		return Report{}, err
	}

	defer doc.done()

	opts = doc.opts
	filterOptions := BuildFilterOptions(opts)

	fontsMissing, err := office.exportTrackingFonts(outputDir, func() error {
		return doc.SaveAs(outputPath, "pdf", filterOptions)
	})
	if err != nil {
		return Report{}, err
	}

	links := doc.links
	if links == nil {
		found, err := mayHoldFileLinks(outputPath, opts)
		if err != nil {
			return Report{}, fmt.Errorf("%w: looking for links to files: %w", ErrSaveFailed, err)
		}

		if found {
			links = &pageLinks{}
		}
	}

	if links != nil {
		err = settleLinks(outputPath, doc.path, opts, *links)
		if err != nil {
			return Report{}, fmt.Errorf("%w: settling the links: %w", ErrSaveFailed, err)
		}
	}

	if len(doc.kept) > 0 {
		err = keepPages(outputPath, doc.kept)
		if err != nil {
			return Report{}, fmt.Errorf("%w: leaving out pages: %w", ErrSaveFailed, err)
		}
	}

	if marginsAroundSheets(doc.Document, opts) {
		margins, err := singlePageMargins(opts)
		if err != nil {
			return Report{}, err
		}

		err = growPages(outputPath, margins)
		if err != nil {
			return Report{}, fmt.Errorf("%w: adding the margins: %w", ErrSaveFailed, err)
		}
	}

	g := resolveGeometry(opts)
	if g.isSet() && (doc.Type() == PresentationDocument || doc.Type() == DrawingDocument) {
		err = fitPages(outputPath, g)
		if err != nil {
			return Report{}, fmt.Errorf("%w: fitting the pages to the paper: %w", ErrSaveFailed, err)
		}
	}

	report := pageReport(doc.Document, opts)
	report.FontsMissing = fontsMissing

	return report, nil
}

// CountPages loads and prepares a document as [Convert] does, and returns the
// [Report.PageCount] and [Report.HiddenSlides] an export would report,
// without exporting it. A caller can then split a long document into several
// exports, each with its own [Options.PageRanges], so that LibreOffice holds
// the pictures of one part at a time.
func CountPages(office *Office, inputPath string, opts Options) (Report, error) {
	doc, err := open(office, inputPath, office.profileDir, opts)
	if err != nil {
		return Report{}, err
	}

	defer doc.done()

	return pageReport(doc.Document, doc.opts), nil
}

// preparedDocument is a loaded document that is ready for its export.
type preparedDocument struct {
	*Document

	// path is the file LibreOffice opened: the input or a copy of its text.
	path string

	// opts are the options to export this document with.
	opts Options

	// kept lists the pages to keep of the PDF, all of them when it is empty: the
	// export writes those of the sheets or slides that are left out too.
	kept []int

	// links tells how to settle the links of the export, nil when it leaves
	// nothing out.
	links *pageLinks

	// done closes the document.
	done func()
}

// open loads a document with the load options and password of opts, then
// prepares it through a Basic macro. Its working files go in dir. The caller
// calls done when it no longer needs the document.
func open(office *Office, inputPath, dir string, opts Options) (*preparedDocument, error) {
	if err := ValidateLocale(opts.Locale); err != nil {
		return nil, err
	}

	if err := validatePageSetup(opts); err != nil {
		return nil, err
	}

	if err := validateCSVOptions(opts); err != nil {
		return nil, err
	}

	loadPath, opts, removeText, err := readText(inputPath, dir, opts)
	if err != nil {
		return nil, err
	}

	restoreMode := withoutWritePermission(loadPath)
	cleanUp := func() {
		restoreMode()
		removeText()
	}

	formulas := recalculationFor(opts, inputPath)

	doc, err := openPrepared(office, loadPath, opts, formulas, "")
	if lost, ok := errors.AsType[*lostResultsError](err); ok {
		if lost.kept == "" {
			formulas = recalculateNone
		}

		doc, err = openPrepared(office, loadPath, opts, formulas, lost.kept)
	}

	if err != nil {
		cleanUp()
		return nil, err
	}

	doc.done = func() {
		doc.Close()
		cleanUp()
	}

	return doc, nil
}

// openPrepared loads the document at path and prepares it. kept is the one of a
// [lostResultsError], empty for the first load. It closes the document when it
// fails.
func openPrepared(office *Office, path string, opts Options, formulas recalculation, kept string) (*preparedDocument, error) {
	doc, err := office.LoadDocumentWithPassword(path, BuildLoadOptions(opts), opts.Password)
	if err != nil {
		return nil, err
	}

	margins := marginsParameter(opts)
	if marginsAroundSheets(doc, opts) {
		// Convert adds them to the exported pages. Those that cannot fit fail
		// now rather than after the export.
		_, err = singlePageMargins(opts)
		if err != nil {
			doc.Close()
			return nil, err
		}

		margins = ""
	}

	sheets := doc.sheets()

	uses, err := sheetsParameter(sheets, opts)
	if err != nil {
		doc.Close()
		return nil, err
	}

	count, hidden := doc.pages()
	slides := slidePages(doc.Type(), count, hidden, opts)

	// A document that the PDF also holds keeps what its slides show.
	var printed string
	if !opts.AddOriginalDocumentAsStream {
		printed = slidesParameter(count, slides)
	}

	// The macro always runs: hiding tracked changes is the default.
	setup, err := office.prepareDocument(preparation{
		geometry:          resolveGeometry(opts),
		updateIndexes:     opts.UpdateIndexes,
		disableCalcHeader: opts.DisableCalcHeader,
		showChanges:       opts.ShowTrackedChanges,
		hideFolder:        opts.HideDocumentFolder,
		margins:           margins,
		fitToPages:        fitToPagesParameter(opts),
		sheetSetup:        sheetSetupParameter(opts, formulas),
		keptResults:       kept,
		sheets:            uses,
		singlePageSheets:  opts.SinglePageSheets,
		embedsDocument:    opts.AddOriginalDocumentAsStream,
		slides:            printed,
		countPages:        len(sheets) > 0 && (opts.SinglePageSheets || opts.PageRanges != ""),
	})
	if err != nil {
		doc.Close()
		return nil, err
	}

	prepared := &preparedDocument{Document: doc, path: path, opts: opts}

	switch {
	case opts.SinglePageSheets && len(sheets) > 0:
		prepared.opts, prepared.kept, err = withSheetPages(opts, setup.sheetPages)
		if err != nil {
			doc.Close()
			return nil, err
		}
	case len(slides) > 0:
		prepared.opts, prepared.kept = withSlidePages(doc.Type(), opts, count, slides)
	}

	prepared.links = exportLinks(doc.Type(), opts, uses, count, hidden, setup, prepared.kept)

	return prepared, nil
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
