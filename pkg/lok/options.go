package lok

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// PaperFormat represents a paper size from the com.sun.star.view.PaperFormat
// enum.
type PaperFormat int

const (
	// PaperFormatA3 selects the A3 paper size.
	PaperFormatA3 PaperFormat = 0
	// PaperFormatA4 selects the A4 paper size.
	PaperFormatA4 PaperFormat = 1
	// PaperFormatA5 selects the A5 paper size.
	PaperFormatA5 PaperFormat = 2
	// PaperFormatB4 selects the B4 paper size.
	PaperFormatB4 PaperFormat = 3
	// PaperFormatB5 selects the B5 paper size.
	PaperFormatB5 PaperFormat = 4
	// PaperFormatLetter selects the US Letter paper size.
	PaperFormatLetter PaperFormat = 5
	// PaperFormatLegal selects the US Legal paper size.
	PaperFormatLegal PaperFormat = 6
	// PaperFormatTabloid selects the Tabloid paper size.
	PaperFormatTabloid PaperFormat = 7
	// PaperFormatUser selects a custom size set by PaperWidth and PaperHeight.
	PaperFormatUser PaperFormat = 8
)

// Options configures PDF export behavior for LibreOffice document conversion.
//
// Most fields map directly to UNO filter properties passed to saveAs via
// [BuildFilterOptions]. Several fields are handled separately by the
// conversion layer:
//   - Landscape, PaperFormat, PaperWidth, PaperHeight, KeepPageOrientation,
//     MarginTop, MarginRight, MarginBottom, MarginLeft, FitToPagesWide,
//     FitToPagesTall, RepeatRows, PrintGridlines, PrintHeadings, Recalculate,
//     UpdateIndexes, DisableCalcHeader, ShowTrackedChanges,
//     HideDocumentFolder, Sheets, SheetNumbers, ExportHiddenSheets: applied to the document by a
//     Basic macro before export. See [Convert].
//   - Password: answers the document-password request on load.
//   - EnableMacros, FilterOptions, CSVSeparators, CSVAsText, Locale: passed as
//     document load options.
type Options struct {
	// Landscape sets the page orientation to landscape before export. A page
	// of a presentation or a drawing scales down to fit its turned paper, as
	// with PaperFormat. Not a filter option.
	Landscape bool

	// PageRanges limits export to the specified pages (e.g., "1-3,5"). It
	// numbers the slides of a presentation, hidden ones included, and the pages
	// of the sheets that Sheets, SheetNumbers and ExportHiddenSheets select, one
	// a sheet with SinglePageSheets. A link to a page that is left out leads
	// nowhere.
	// [Convert] fails with [ErrSaveFailed] when it selects no page, and, with
	// SinglePageSheets, when it repeats one or holds something else than a
	// range. Maps to UNO property "PageRange".
	PageRanges string

	// Password opens an encrypted document. Answers LibreOffice's password
	// request rather than being passed as a load option. Not a filter option.
	Password string //nolint:gosec // document open password, not a credential

	// UpdateIndexes refreshes table of contents and indexes before export.
	// Not a filter option.
	UpdateIndexes bool

	// EnableMacros runs the document's macros, including the ones bound to
	// document events such as load, without asking. Defaults to false: the
	// document's macros never run. Only enable it for trusted documents.
	// Passed as document load options. Not a filter option.
	EnableMacros bool

	// FilterOptions sets the LibreOffice import filter options, passed
	// through as the FilterOptions load property. Empty keeps the filter's
	// defaults, except for a .csv or a .tsv input, where [Convert] builds the
	// token [DefaultCSVFilterOptions] describes: LibreOfficeKit gives the CSV
	// filter no separator otherwise, and every line lands in one cell. The value
	// is filter specific, so only set it for the format of the input. Not a
	// filter option of the PDF export.
	FilterOptions string

	// CSVSeparators lists the characters that separate the fields of a .csv or a
	// .tsv input, up to eight, such as ";" or "|\t". Each one separates. Empty
	// takes the one that a first line such as sep=; names, else the comma, the
	// semicolon and the tab for a .csv, and the tab for a .tsv. That line never
	// prints, as in Excel. [Convert] rejects a double quote, a line break, a NUL
	// and a character above U+FFFF with [ErrInvalidCSVOptions]. Not a filter
	// option of the PDF export.
	CSVSeparators string

	// CSVAsText prints each value of a .csv or a .tsv input as it is written,
	// aligned to the left: "00123" keeps its zeros, and "1/2" is no date. By
	// default, LibreOffice detects numbers, dates and formulas. Not a filter
	// option of the PDF export.
	CSVAsText bool

	// Locale formats the document's locale-dependent content as a BCP 47
	// language tag such as "en-AU" or "de-DE": built-in date, time, number and
	// currency formats, date fields, and the fallback paper size of a document
	// that sets none. Content that carries its own language keeps it. Empty
	// follows the system locale, as soffice does. [Convert] rejects a value
	// that is not a language tag with [ErrInvalidLocale]. Passed as the
	// Language load option. Not a filter option.
	Locale string

	// DisableCalcHeader turns off the page header of every spreadsheet page
	// style. Calc prints the sheet name there by default, and a plain-text
	// import such as CSV names its only sheet after the input file, so the
	// header leaks the file name. Not a filter option.
	DisableCalcHeader bool

	// ShowTrackedChanges exports tracked changes (insertions and deletions) as
	// marked up. Defaults to false: the document is exported as if every
	// change were accepted. Not a filter option.
	ShowTrackedChanges bool

	// HideDocumentFolder hides the folder the document is converted in from
	// the fields that print it: a field that shows the path of the file, such
	// as FILENAME \p in Word or &[Path]&[File] in the header of a workbook,
	// shows its name alone, and a field that shows only the folder shows
	// nothing. LibreOffice reads &[Path] as the whole path, so that one alone
	// shows the name too. The document that AddOriginalDocumentAsStream embeds
	// has them changed as well. Defaults to false. Not a filter option.
	HideDocumentFolder bool

	// PaperFormat sets the paper format applied to the page styles before
	// export. Use [PaperFormatUser] with PaperWidth/PaperHeight for custom
	// sizes. Presentations and drawings have no page styles: each of their
	// pages scales down to fit the paper, never up, and is centered on it. -1
	// means unset (default). Not a filter option.
	PaperFormat PaperFormat

	// PaperWidth sets the custom paper width in 1/100mm. Only used when
	// PaperFormat is [PaperFormatUser]. Not a filter option.
	PaperWidth int

	// PaperHeight sets the custom paper height in 1/100mm. Only used when
	// PaperFormat is [PaperFormatUser]. Not a filter option.
	PaperHeight int

	// KeepPageOrientation turns the paper of PaperFormat to the orientation of
	// each page: a landscape page takes it in landscape. Otherwise every page
	// takes the paper as it is. Landscape, which turns every page, wins. Not a
	// filter option.
	KeepPageOrientation bool

	// MarginTop sets the distance from the top edge of the page to its content
	// in 1/100mm, on every page of a spreadsheet or a text document. Nil keeps
	// the document's own margin, and 0 is a margin. A header stays where it is
	// while it fits in the margin. It moves toward the edge otherwise, and the
	// content starts below it when the edge is not enough. Presentations and
	// drawings have no margins. [Convert] rejects a negative margin with
	// [ErrInvalidPageSetup], and margins that leave no room for the content on
	// a page that prints with [ErrMarginsTooLarge]. Not a filter option.
	MarginTop *int

	// MarginRight sets the right margin as MarginTop sets the top one: the
	// outer one in a document with mirrored margins. Not a filter option.
	MarginRight *int

	// MarginBottom sets the bottom margin as MarginTop sets the top one, with
	// the footer in place of the header. Not a filter option.
	MarginBottom *int

	// MarginLeft sets the left margin as MarginRight sets the right one: the
	// inner one in a document with mirrored margins. Not a filter option.
	MarginLeft *int

	// FitToPagesWide shrinks each sheet of a spreadsheet to print on at most
	// that many pages across, from 1 to 32767. It never enlarges a sheet, and
	// replaces the scale and the fit of the document. When FitToPagesTall is
	// set too, the smaller scale wins. LibreOffice shrinks no further than 10%,
	// so a larger sheet takes more pages. Nil takes as many pages as the sheet
	// needs, or keeps the document's setup when FitToPagesTall is nil too.
	// [Convert] rejects a count out of range, or together with
	// SinglePageSheets, with [ErrInvalidPageSetup]. Not a filter option.
	FitToPagesWide *int

	// FitToPagesTall shrinks each sheet of a spreadsheet to print on at most
	// that many pages down, as FitToPagesWide does across. Not a filter option.
	FitToPagesTall *int

	// RepeatRows prints that many rows from the top of each sheet of a
	// spreadsheet again at the top of each of its pages, from 1 to 1048576, in
	// place of the rows the document repeats. Nil keeps those. [Convert] rejects
	// a count out of range, or together with SinglePageSheets, with
	// [ErrInvalidPageSetup], and rows that leave no room on a page for another
	// one with [ErrRepeatRowsTooLarge]. Not a filter option.
	RepeatRows *int

	// PrintGridlines prints the grid between the cells of a spreadsheet, or
	// leaves it out when false. Nil keeps the document's setting, off for a CSV.
	// LibreOffice draws the grid of a single page out of place, and no headings
	// there: [Convert] rejects a true PrintGridlines or PrintHeadings together
	// with SinglePageSheets with [ErrInvalidPageSetup]. Not a filter option.
	PrintGridlines *bool

	// PrintHeadings prints the row numbers and the column letters of a
	// spreadsheet as PrintGridlines does the grid. Not a filter option.
	PrintHeadings *bool

	// Recalculate computes every formula of a spreadsheet again instead of
	// printing the results stored in the file. A formula LibreOffice cannot
	// compute keeps its stored result, which takes up to half a millisecond each.
	//
	// Whatever the value, [Convert] also computes them for an Excel workbook that
	// asks for a full calculation on load. No stored result then turns into an
	// error, and the file keeps them all when more than 2000 would. Not a filter
	// option.
	Recalculate bool

	// ExportFormFields preserves PDF form fields in the output.
	// Defaults to false, matching LibreOffice.
	ExportFormFields bool

	// AllowDuplicateFieldNames allows duplicate form field names.
	AllowDuplicateFieldNames bool

	// ExportBookmarks includes bookmarks in the PDF.
	ExportBookmarks bool

	// ExportBookmarksToPdfDestination exports bookmarks as named destinations.
	// Maps to UNO property "ExportBookmarksToPDFDestination".
	ExportBookmarksToPdfDestination bool

	// ExportPlaceholders exports placeholder fields.
	ExportPlaceholders bool

	// ExportNotes includes comments/notes in the PDF.
	ExportNotes bool

	// ExportNotesPages exports notes pages (Impress).
	ExportNotesPages bool

	// ExportOnlyNotesPages exports the notes pages without the slides,
	// whatever ExportNotesPages says.
	ExportOnlyNotesPages bool

	// ExportNotesInMargin places notes in the page margin.
	ExportNotesInMargin bool

	// ConvertOooTargetToPdfTarget converts internal links to PDF targets.
	// Maps to UNO property "ConvertOOoTargetToPDFTarget".
	ConvertOooTargetToPdfTarget bool

	// ExportLinksRelativeFsys exports filesystem links as relative, those the
	// document holds as absolute too. A link it holds as relative stays relative
	// without it.
	ExportLinksRelativeFsys bool

	// ExportHiddenSlides includes hidden slides in the PDF (Impress).
	ExportHiddenSlides bool

	// SkipEmptyPages omits empty pages from the output.
	// Maps to UNO property "IsSkipEmptyPages".
	SkipEmptyPages bool

	// AddOriginalDocumentAsStream embeds the source document in the PDF, with
	// the page setup of these options. It is whole, even where the PDF leaves
	// pages out. With SinglePageSheets, the links between sheets then stay only
	// when each sheet that prints fits an ordinary page.
	// Maps to UNO property "IsAddStream".
	AddOriginalDocumentAsStream bool

	// SinglePageSheets prints each spreadsheet sheet on a single page of its
	// size, without the margins of the document. The margins set here go around
	// the sheet, and shrink when the page would pass the 5,080 mm a PDF page can
	// measure. An empty sheet has no page: a workbook of empty sheets prints one
	// blank page of its paper. PageRanges numbers the sheets that print.
	SinglePageSheets bool

	// Sheets prints only the sheets of a spreadsheet with these names, matched
	// exactly, in the order of the workbook. A hidden sheet prints when it is
	// named. [Convert] rejects a name the workbook does not have with
	// [ErrUnknownSheet]. With SheetNumbers, the sheets of both print. Not a
	// filter option.
	Sheets []string

	// SheetNumbers selects sheets as Sheets does, by their position in the
	// workbook, from 1, hidden sheets counted. Not a filter option.
	SheetNumbers []int

	// ExportHiddenSheets prints the hidden sheets of a spreadsheet too. They
	// are left out otherwise, even with a print range. It has no effect with
	// Sheets or SheetNumbers. Not a filter option.
	ExportHiddenSheets bool

	// LosslessImageCompression uses lossless compression for images.
	// Maps to UNO property "UseLosslessCompression".
	LosslessImageCompression bool

	// Quality sets the JPEG compression quality (1-100).
	Quality int

	// ReduceImageResolution downscales images to MaxImageResolution.
	// Defaults to true, matching LibreOffice.
	ReduceImageResolution bool

	// MaxImageResolution sets the target DPI when ReduceImageResolution is true.
	MaxImageResolution int

	// PDFVersion selects the PDF version (0=standard, 1=PDF/A-1b, 2=PDF/A-2b,
	// 3=PDF/A-3b, 4=PDF/A-4). Maps to UNO property "SelectPdfVersion".
	PDFVersion int

	// PDFUniversalAccess enables PDF/UA (Universal Accessibility) compliance.
	// PDF/UA requires a tagged PDF, so it also turns TaggedPdf on.
	// Maps to UNO property "PDFUACompliance".
	PDFUniversalAccess bool

	// TaggedPdf writes the document structure as PDF tags, for accessibility
	// tools. Maps to UNO property "UseTaggedPDF".
	TaggedPdf bool

	// EmbedStandardFonts embeds the 14 standard PDF fonts instead of
	// referencing them, as PDF/A and PDF/UA require. Maps to UNO property
	// "EmbedStandardFonts".
	EmbedStandardFonts bool

	// NativeWatermarkText draws one watermark with the given text across the
	// middle of each page. Maps to UNO property "Watermark".
	NativeWatermarkText string

	// NativeWatermarkColor sets the watermark color as a 0xRRGGBB integer.
	// Nil keeps LibreOffice's default color, and 0 is black. Maps to UNO
	// property "WatermarkColor".
	NativeWatermarkColor *int

	// NativeWatermarkFontHeight sets the watermark font height in points.
	// 0 lets LibreOffice fit the text to the page, so lok never passes it:
	// LibreOffice would draw an explicit 0 at its 12 pt default. Maps to UNO
	// property "WatermarkFontHeight".
	NativeWatermarkFontHeight int

	// NativeWatermarkRotateAngle sets the watermark rotation in tenths of a
	// degree, counterclockwise. Nil keeps LibreOffice's default, which runs
	// the text along the longer side of the page, and 0 draws it horizontal.
	// Maps to UNO property "WatermarkRotateAngle".
	NativeWatermarkRotateAngle *int

	// NativeWatermarkFontName sets the watermark font. Empty keeps
	// LibreOffice's default font. Maps to UNO property "WatermarkFontName".
	NativeWatermarkFontName string

	// NativeTiledWatermarkText repeats the given text as a watermark tiled
	// over each page. Maps to UNO property "TiledWatermark".
	NativeTiledWatermarkText string

	// InitialView sets the initial view mode (0=default, 1=bookmarks, 2=thumbnails).
	InitialView int

	// InitialPage sets the page displayed when the PDF is opened, counted
	// from 1.
	InitialPage int

	// Magnification sets the default magnification mode.
	Magnification int

	// Zoom sets the default zoom percentage.
	Zoom int

	// PageLayout sets the page layout the viewer opens with: 0 = default,
	// 1 = SinglePage, 2 = OneColumn (continuous), 3 = TwoColumnRight (facing
	// pages, odd pages on the right); other values = default.
	PageLayout int

	// FirstPageOnLeft has no effect: LibreOffice resets it, so a facing
	// layout always opens on TwoColumnRight.
	FirstPageOnLeft bool

	// ResizeWindowToInitialPage resizes the viewer window to the first page.
	ResizeWindowToInitialPage bool

	// CenterWindow centers the viewer window on screen.
	CenterWindow bool

	// OpenInFullScreenMode opens the PDF in full-screen mode.
	OpenInFullScreenMode bool

	// DisplayPDFDocumentTitle shows the document title in the viewer title bar.
	// Defaults to true, matching LibreOffice. LibreOffice writes
	// /DisplayDocTitle true whatever the value when the PDF is PDF/UA.
	DisplayPDFDocumentTitle bool

	// HideViewerMenubar hides the menu bar in the PDF viewer.
	HideViewerMenubar bool

	// HideViewerToolbar hides the toolbar in the PDF viewer.
	HideViewerToolbar bool

	// HideViewerWindowControls hides window controls in the PDF viewer.
	HideViewerWindowControls bool

	// UseTransitionEffects enables slide transition effects in the PDF.
	UseTransitionEffects bool

	// OpenBookmarkLevels sets how many bookmark levels are shown (-1=all).
	OpenBookmarkLevels int
}

// DefaultCSVFilterOptions is the import filter token [Convert] applies to a
// .csv input in UTF-8 when the options set nothing about it.
//
// The token has ten comma-separated positions, as documented in the CSV filter
// options of the LibreOffice developer guide
// (https://wiki.documentfoundation.org/Documentation/DevGuide/Spreadsheet_Documents#Filter_Options_for_the_CSV_Filter):
//
//  1. Field separators as decimal ASCII codes joined by "/": 44 (comma), 59
//     (semicolon) and 9 (tab), or the one the first line names. See
//     [Options.CSVSeparators].
//  2. Text delimiter: 34 (").
//  3. Character set: 76 (UTF-8), or the one [Convert] finds.
//  4. First line to import: 1, or 2 after a line that names the separator.
//  5. Cell formats per column: empty, so every column is detected, or text
//     for every column with [Options.CSVAsText].
//  6. Language identifier: 0 (system default).
//  7. Quoted field as text: false, so "1" in quotes is still a number.
//  8. Detect special numbers: true, so dates and similar are recognized.
//  9. Save cell contents as shown: true.
//  10. Remove spaces: false, so leading and trailing spaces are kept.
const DefaultCSVFilterOptions = "44/59/9,34,76,1,,0,false,true,true,false"

// DefaultOptions returns [Options] with lok's PDF export defaults. They follow
// LibreOffice's, but ExportNotes and SkipEmptyPages, which LibreOffice turns
// on and lok leaves off.
func DefaultOptions() Options {
	return Options{
		ExportBookmarks:         true,
		Quality:                 90,
		MaxImageResolution:      300,
		ReduceImageResolution:   true,
		InitialPage:             1,
		Zoom:                    100,
		UseTransitionEffects:    true,
		DisplayPDFDocumentTitle: true,
		OpenBookmarkLevels:      -1,
		PaperFormat:             -1,
	}
}

// filterProp represents a single UNO property value in the filter options JSON.
type filterProp struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}

// BuildFilterOptions serializes [Options] into a JSON string suitable for
// LibreOffice's saveAs filter options parameter.
//
// Every bool and int field is sent, whatever its value. Empty strings, nil
// pointers and a NativeWatermarkFontHeight of 0 are left out. Landscape,
// Password, and UpdateIndexes are not filter options and are always excluded.
func BuildFilterOptions(opts Options) string {
	props := make(map[string]filterProp)

	// LibreOffice's export filter turns on ExportNotes and IsSkipEmptyPages
	// when they are absent, so a value left out for matching lok's default
	// would not reach it. Sending every value keeps LibreOffice's defaults
	// from applying.
	addBool := func(name string, val bool) {
		props[name] = filterProp{Type: "boolean", Value: val}
	}

	addLong := func(name string, val int) {
		props[name] = filterProp{Type: "long", Value: val}
	}

	// addOptLong sends a set pointer even when it points to the zero value:
	// LibreOffice tells an unset property from 0.
	addOptLong := func(name string, v *int) {
		if v != nil {
			props[name] = filterProp{Type: "long", Value: *v}
		}
	}

	addString := func(name string, val string) {
		if val != "" {
			props[name] = filterProp{Type: "string", Value: val}
		}
	}

	// String properties.
	addString("PageRange", opts.PageRanges)
	addString("Watermark", opts.NativeWatermarkText)
	addString("WatermarkFontName", opts.NativeWatermarkFontName)
	addString("TiledWatermark", opts.NativeTiledWatermarkText)

	// Bool properties.
	addBool("ExportFormFields", opts.ExportFormFields)
	addBool("AllowDuplicateFieldNames", opts.AllowDuplicateFieldNames)
	addBool("ExportBookmarks", opts.ExportBookmarks)
	addBool("ExportBookmarksToPDFDestination", opts.ExportBookmarksToPdfDestination)
	addBool("ExportPlaceholders", opts.ExportPlaceholders)
	addBool("ExportNotes", opts.ExportNotes)
	// LibreOffice ignores ExportOnlyNotesPages without ExportNotesPages.
	addBool("ExportNotesPages", opts.ExportNotesPages || opts.ExportOnlyNotesPages)
	addBool("ExportOnlyNotesPages", opts.ExportOnlyNotesPages)
	addBool("ExportNotesInMargin", opts.ExportNotesInMargin)
	addBool("ConvertOOoTargetToPDFTarget", opts.ConvertOooTargetToPdfTarget)
	addBool("ExportLinksRelativeFsys", opts.ExportLinksRelativeFsys)
	addBool("ExportHiddenSlides", opts.ExportHiddenSlides)
	addBool("IsSkipEmptyPages", opts.SkipEmptyPages)
	addBool("IsAddStream", opts.AddOriginalDocumentAsStream)
	addBool("SinglePageSheets", opts.SinglePageSheets)
	addBool("UseLosslessCompression", opts.LosslessImageCompression)
	addBool("ReduceImageResolution", opts.ReduceImageResolution)
	addBool("PDFUACompliance", opts.PDFUniversalAccess)
	addBool("UseTaggedPDF", opts.TaggedPdf || opts.PDFUniversalAccess)
	addBool("EmbedStandardFonts", opts.EmbedStandardFonts)
	addBool("FirstPageOnLeft", opts.FirstPageOnLeft)
	addBool("ResizeWindowToInitialPage", opts.ResizeWindowToInitialPage)
	addBool("CenterWindow", opts.CenterWindow)
	addBool("OpenInFullScreenMode", opts.OpenInFullScreenMode)
	addBool("DisplayPDFDocumentTitle", opts.DisplayPDFDocumentTitle)
	addBool("HideViewerMenubar", opts.HideViewerMenubar)
	addBool("HideViewerToolbar", opts.HideViewerToolbar)
	addBool("HideViewerWindowControls", opts.HideViewerWindowControls)
	addBool("UseTransitionEffects", opts.UseTransitionEffects)

	// Long properties.
	addLong("Quality", opts.Quality)
	addLong("MaxImageResolution", opts.MaxImageResolution)
	addLong("SelectPdfVersion", opts.PDFVersion)
	addLong("InitialView", opts.InitialView)
	addLong("InitialPage", opts.InitialPage)
	addLong("Magnification", opts.Magnification)
	addLong("Zoom", opts.Zoom)
	addLong("PageLayout", opts.PageLayout)
	addLong("OpenBookmarkLevels", opts.OpenBookmarkLevels)
	// LibreOffice fits the watermark text to the page only when
	// WatermarkFontHeight is absent, so 0 stays out.
	if opts.NativeWatermarkFontHeight != 0 {
		addLong("WatermarkFontHeight", opts.NativeWatermarkFontHeight)
	}
	addOptLong("WatermarkColor", opts.NativeWatermarkColor)
	addOptLong("WatermarkRotateAngle", opts.NativeWatermarkRotateAngle)

	data, err := json.Marshal(props)
	if err != nil {
		// All values are primitive types, so Marshal cannot fail in practice.
		panic(fmt.Sprintf("lok: failed to marshal filter options: %v", err))
	}

	return string(data)
}

// geometry describes the page orientation and size to apply before export.
// width and height are in 1/100 mm; 0 means keep the document's current size.
// keepOrientation turns that size to the orientation of each page.
type geometry struct {
	landscape       bool
	width           int
	height          int
	keepOrientation bool
}

// isSet reports whether g changes any page.
func (g geometry) isSet() bool {
	return g.landscape || g.hasPaper()
}

func (g geometry) hasPaper() bool {
	return g.width > 0 && g.height > 0
}

// paperFor returns the size, in points, of the paper of a page of width by
// height points.
func (g geometry) paperFor(width, height float64) (paperWidth, paperHeight float64) {
	if !g.hasPaper() {
		if g.landscape {
			return max(width, height), min(width, height)
		}

		return width, height
	}

	paperWidth, paperHeight = float64(g.width)*72/2540, float64(g.height)*72/2540
	if g.keepOrientation && (width > height) != (paperWidth > paperHeight) {
		return paperHeight, paperWidth
	}

	return paperWidth, paperHeight
}

// resolveGeometry derives the page geometry from [Options]. A zero geometry
// leaves the page styles untouched. When a paper format and landscape are both
// set, the dimensions are oriented to landscape.
func resolveGeometry(opts Options) geometry {
	g := geometry{landscape: opts.Landscape}

	if opts.PaperFormat == PaperFormatUser {
		g.width, g.height = opts.PaperWidth, opts.PaperHeight
	} else if opts.PaperFormat >= 0 {
		g.width, g.height = paperFormatDimensions(opts.PaperFormat)
	}

	if g.landscape && g.width > 0 && g.height > 0 && g.width < g.height {
		g.width, g.height = g.height, g.width
	}

	g.keepOrientation = opts.KeepPageOrientation && !opts.Landscape && g.hasPaper()

	return g
}

// paperFormatDimensions returns the width and height of a paper format in
// 1/100 mm (portrait). It returns 0, 0 for [PaperFormatUser] or an unknown
// format.
func paperFormatDimensions(f PaperFormat) (width, height int) {
	switch f {
	case PaperFormatA3:
		return 29700, 42000
	case PaperFormatA4:
		return 21000, 29700
	case PaperFormatA5:
		return 14800, 21000
	case PaperFormatB4:
		return 25000, 35300
	case PaperFormatB5:
		return 17600, 25000
	case PaperFormatLetter:
		return 21590, 27940
	case PaperFormatLegal:
		return 21590, 35560
	case PaperFormatTabloid:
		return 27940, 43180
	case PaperFormatUser:
		return 0, 0
	default:
		return 0, 0
	}
}

// The macro load options. LibreOfficeKit reads EnableMacrosExecution and
// MacroSecurityLevel, and resets the security level to 1 (medium: ask first)
// on every load.
//
// EnableMacrosExecution is always true. Without it, LibreOffice 26.8.2 and
// later also set the process-wide DisableMacrosExecution, which refuses every
// macro from then on, including the Basic macro that prepares the document
// before export. The security level decides instead: 3 (very high) runs a
// document's macros only from a trusted location, and the profile lists none,
// so they never run; 0 runs them without asking, since nothing can answer a
// prompt. With the process-wide switch left off, a document event can still
// call an application or shared script, as before LibreOffice 26.8.2.
const (
	documentMacrosOff = "EnableMacrosExecution=true,MacroSecurityLevel=3"
	documentMacrosOn  = "EnableMacrosExecution=true,MacroSecurityLevel=0"
)

// localePattern matches the language tags [Options.Locale] accepts: a language
// subtag, an optional script and an optional region, such as "fr", "en-AU",
// "es-419" or "zh-Hans-CN". It keeps the separators of the load options out
// of the value.
var localePattern = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z]{4})?(-(?:[A-Za-z]{2}|[0-9]{3}))?$`)

// ValidateLocale returns [ErrInvalidLocale] when locale is neither empty nor a
// language tag [Options.Locale] accepts.
func ValidateLocale(locale string) error {
	if locale == "" || localePattern.MatchString(locale) {
		return nil
	}

	return fmt.Errorf("%w: %q", ErrInvalidLocale, locale)
}

// loadParameter returns the value options sets for name, the way
// LibreOfficeKit looks for it: the first occurrence, at the start or after a
// comma, up to the next comma.
func loadParameter(options, name string) (string, bool) {
	for part := range strings.SplitSeq(options, ",") {
		if value, ok := strings.CutPrefix(part, name+"="); ok {
			return value, true
		}
	}

	return "", false
}

// documentMacrosRun reports whether a load with options lets the document's
// macros run: EnableMacrosExecution is true and MacroSecurityLevel is not 3,
// the level that keeps them off.
func documentMacrosRun(options string) bool {
	enabled, _ := loadParameter(options, "EnableMacrosExecution")
	level, _ := loadParameter(options, "MacroSecurityLevel")

	return enabled == "true" && level != "3"
}

// BuildLoadOptions builds a document load options string from [Options].
//
// It sets Batch=true unless a password is set. Without it, LibreOfficeKit
// waits on import dialogs a headless process cannot answer, such as Calc's
// text import dialog for a CSV, and the load never returns.
//
// It always sets EnableMacrosExecution=true, with MacroSecurityLevel=3 unless
// [Options.EnableMacros] lowers it to 0, so that the document's macros stay
// off without blocking the macro that prepares the document.
//
// It sets Language to [Options.Locale] when set. The value is not escaped:
// check it with [ValidateLocale] first, as [Convert] does.
//
// Format: comma-separated key=value pairs. The password is not a load
// option: LibreOfficeKit ignores it there, so [Convert] answers the
// document-password request instead.
//
// [Options.FilterOptions] comes last. LibreOfficeKit removes the keys it knows
// (Language, Timezone, Batch, MacroSecurityLevel, ClientVisibleArea and
// EnableMacrosExecution) wherever they sit, and hands the rest to the import
// filter as its FilterOptions property, commas included.
func BuildLoadOptions(opts Options) string {
	var parts []string

	// Batch also makes the load silent, which skips the document-password
	// request. Encrypted documents are ODF or OOXML, whose import shows no
	// dialog, so they load without it.
	if opts.Password == "" {
		parts = append(parts, "Batch=true")
	}

	// The macro keys and Language come before [Options.FilterOptions], so
	// that they hold when the filter options repeat them: LibreOfficeKit reads
	// the first occurrence.
	if opts.EnableMacros {
		parts = append(parts, documentMacrosOn)
	} else {
		parts = append(parts, documentMacrosOff)
	}

	if opts.Locale != "" {
		parts = append(parts, "Language="+opts.Locale)
	}

	if opts.FilterOptions != "" {
		parts = append(parts, opts.FilterOptions)
	}

	return strings.Join(parts, ",")
}
