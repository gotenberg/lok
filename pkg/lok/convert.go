package lok

import (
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
// (landscape, paper format and size), index refresh and the Calc header
// suppression when requested. It exports to PDF with the filter options built
// from opts.
//
// It rejects an invalid [Options.Locale] with [ErrInvalidLocale] before
// loading. A conversion without a locale is not affected by an earlier one
// that set it. See [Office.LoadDocumentWithOptions].
//
// A .csv input (any case) loads with [DefaultCSVFilterOptions] when
// [Options.FilterOptions] is empty. Other formats get no filter options by
// default: the Writer text filter would read the CSV token as an encoding name.
//
// The returned [Report] lists the font families the document asks for that
// LibreOffice drew with another font.
func Convert(office *Office, inputPath, outputPath string, opts Options) (Report, error) {
	if err := ValidateLocale(opts.Locale); err != nil {
		return Report{}, err
	}

	if opts.FilterOptions == "" && strings.EqualFold(filepath.Ext(inputPath), ".csv") {
		opts.FilterOptions = DefaultCSVFilterOptions
	}

	// SinglePageSheets starts each sheet's single page at the workbook's saved
	// scroll position, truncating everything above and to the left of it. Load
	// a copy with that position reset to the top-left cell instead.
	// See https://github.com/gotenberg/gotenberg/issues/1222.
	if opts.SinglePageSheets {
		sanitized := resetCalcScrollPosition(inputPath)
		if sanitized != inputPath {
			defer func() { _ = os.Remove(sanitized) }()
			inputPath = sanitized
		}
	}

	doc, err := office.LoadDocumentWithPassword(inputPath, BuildLoadOptions(opts), opts.Password)
	if err != nil {
		return Report{}, err
	}

	defer doc.Close()

	// The macro always runs: hiding tracked changes is the default.
	g := resolveGeometry(opts)
	err = office.prepareDocument(preparation{
		landscape:         g.landscape,
		width:             g.width,
		height:            g.height,
		updateIndexes:     opts.UpdateIndexes,
		disableCalcHeader: opts.DisableCalcHeader,
		showChanges:       opts.ShowTrackedChanges,
	})
	if err != nil {
		return Report{}, err
	}

	filterOptions := BuildFilterOptions(opts)

	fontsMissing, err := office.exportTrackingFonts(func() error {
		return doc.SaveAs(outputPath, "pdf", filterOptions)
	})
	if err != nil {
		return Report{}, err
	}

	report := Report{FontsMissing: fontsMissing}

	// Read after the export, which has laid the whole document out.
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

	return report, nil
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
