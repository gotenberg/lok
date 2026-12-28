package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/gotenberg/lok/pkg/lok"
)

// trimTarget is the trimMemory target long-running mode asks for after each
// request. LibreOffice ignores a target under 1000. From 1000 on it drops the
// VCL caches (vcl/source/app/lok.cxx, vcl::lok::trimMemory), and above 1000 it
// also calls malloc_trim(0), which hands the memory glibc kept after a free
// back to the system (desktop/source/lib/init.cxx, lo_trimMemory). Without
// malloc_trim, the memory a part of a long document freed stays in the heap,
// and the next parts pile on it. Above 2000 it also joins its threads, which
// restart on the next request: 2000 stops short of that.
const trimTarget = 2000

const (
	exitSuccess = 0
	exitError   = 1
)

func main() {
	ensureAsyncPreemptOff()

	opts := defineFlags()
	flag.Parse()

	if opts.version {
		fmt.Println("lok", versionString())
		os.Exit(exitSuccess)
	}

	opts.lokOpts.PaperFormat = lok.PaperFormat(opts.paperFormat)

	if opts.longRunning {
		os.Exit(runLongRunning(opts))
	}

	os.Exit(runOnce(opts))
}

// ensureAsyncPreemptOff re-executes the process with GODEBUG=asyncpreemptoff=1
// when it is not already set. LibreOffice installs signal handlers without
// SA_ONSTACK, and Go's async preemption (SIGURG) can then crash the runtime.
// GODEBUG must be set before the runtime starts, so the only reliable fix from
// within the binary is to re-exec. This must run before lok.Init.
func ensureAsyncPreemptOff() {
	const want = "asyncpreemptoff=1"

	if slices.Contains(strings.Split(os.Getenv("GODEBUG"), ","), want) {
		return
	}

	exe, err := os.Executable()
	if err != nil {
		// Best effort: warn and continue rather than abort.
		fmt.Fprintf(os.Stderr, "warning: could not enable %s: %v\n", want, err)
		return
	}

	godebug := want
	if existing := os.Getenv("GODEBUG"); existing != "" {
		godebug = existing + "," + want
	}

	// Replace any existing GODEBUG entry rather than appending a duplicate,
	// otherwise the new value may be ignored and the process re-execs forever.
	env := make([]string, 0, len(os.Environ())+1)
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "GODEBUG=") {
			continue
		}
		env = append(env, e)
	}
	env = append(env, "GODEBUG="+godebug)

	// Re-exec this same binary with its own arguments to set GODEBUG before the
	// runtime starts. The executable and arguments are this process's own, not
	// external input.
	if err := syscall.Exec(exe, os.Args, env); err != nil { //nolint:gosec // re-exec of self with own args
		fmt.Fprintf(os.Stderr, "warning: could not enable %s: %v\n", want, err)
	}
}

// cliOptions holds all parsed flag values.
type cliOptions struct {
	// Required paths.
	inputPath   string
	outputPath  string
	programPath string

	// Optional user profile directory, kept after exit.
	userProfilePath string

	// Long-running mode.
	longRunning bool

	// Print the version and exit.
	version bool

	// Raw paper format flag (-1 = unset).
	paperFormat int

	// Build lok.Options from these.
	lokOpts lok.Options
}

func defineFlags() *cliOptions {
	opts := &cliOptions{}

	// Required.
	flag.StringVar(&opts.inputPath, "input-path", "", "Path to the input document")
	flag.StringVar(&opts.outputPath, "output-path", "", "Path for the output PDF")
	flag.StringVar(&opts.programPath, "libreoffice-program-path", "/usr/lib/libreoffice/program", "LibreOffice program directory")
	flag.StringVar(&opts.userProfilePath, "user-profile-path", "", "LibreOffice user profile directory, kept on exit (default: a private temporary profile)")

	// Mode.
	flag.BoolVar(&opts.longRunning, "long-running", false, "Read JSON requests from stdin, write responses to stdout")
	flag.BoolVar(&opts.version, "version", false, "Print the lok version")

	// Defaults from lok.DefaultOptions().
	defaults := lok.DefaultOptions()
	o := &opts.lokOpts

	// Document load options.
	flag.StringVar(&o.Password, "password", "", "Document open password")
	flag.StringVar(&o.FilterOptions, "filter-options", "", "LibreOffice import filter options (empty: the CSV token for a .csv or .tsv input)")
	flag.StringVar(&o.CSVSeparators, "csv-separators", "", "Characters that separate the fields of a .csv or .tsv input, up to 8 (empty: comma, semicolon and tab for .csv, tab for .tsv)")
	flag.BoolVar(&o.CSVAsText, "csv-as-text", false, "Print the values of a .csv or .tsv input as they are written, instead of detecting numbers, dates and formulas")
	flag.BoolVar(&o.EnableMacros, "enable-macros", false, "Run the document's macros, including load-event ones (trusted documents only)")
	flag.StringVar(&o.Locale, "locale", "", "BCP 47 language tag for locale-dependent formats and the fallback paper size, e.g., \"en-AU\" (empty: the system locale)")

	// Printer descriptor options.
	flag.BoolVar(&o.Landscape, "landscape", false, "Set landscape orientation")
	flag.IntVar(&opts.paperFormat, "paper-format", -1, "Paper format (0=A3, 1=A4, 2=A5, 3=B4, 4=B5, 5=Letter, 6=Legal, 7=Tabloid, 8=User)")
	flag.IntVar(&o.PaperWidth, "paper-width", 0, "Custom paper width in 1/100mm (requires --paper-format 8)")
	flag.IntVar(&o.PaperHeight, "paper-height", 0, "Custom paper height in 1/100mm (requires --paper-format 8)")
	flag.BoolVar(&o.KeepPageOrientation, "keep-page-orientation", false, "Turn the paper to the orientation of each page (ignored with --landscape)")
	flag.Func("margin-top", "Distance from the top edge of the page to its content in `1/100mm` (unset=the document's own, 0=none)", setOptionalInt(&o.MarginTop))
	flag.Func("margin-right", "Distance from the right edge of the page to its content in `1/100mm` (unset=the document's own, 0=none)", setOptionalInt(&o.MarginRight))
	flag.Func("margin-bottom", "Distance from the bottom edge of the page to its content in `1/100mm` (unset=the document's own, 0=none)", setOptionalInt(&o.MarginBottom))
	flag.Func("margin-left", "Distance from the left edge of the page to its content in `1/100mm` (unset=the document's own, 0=none)", setOptionalInt(&o.MarginLeft))
	flag.Func("fit-to-pages-wide", "Shrink each sheet to print on at most that many `pages` across (unset=as many as it needs)", setOptionalInt(&o.FitToPagesWide))
	flag.Func("fit-to-pages-tall", "Shrink each sheet to print on at most that many `pages` down (unset=as many as it needs)", setOptionalInt(&o.FitToPagesTall))
	flag.Func("repeat-rows", "Repeat that many `rows` from the top of each sheet on each of its pages (unset=the document's own)", setOptionalInt(&o.RepeatRows))
	flag.BoolFunc("print-gridlines", "Print the cell grid of a spreadsheet (unset=the document's own setting, false=none)", setOptionalBool(&o.PrintGridlines))
	flag.BoolFunc("print-headings", "Print the row numbers and column letters of a spreadsheet (unset=the document's own setting, false=none)", setOptionalBool(&o.PrintHeadings))
	flag.BoolVar(&o.Recalculate, "recalculate", false, "Compute every formula of a spreadsheet again instead of printing the stored results")

	// Document commands.
	flag.BoolVar(&o.UpdateIndexes, "update-indexes", false, "Rebuild TOC and indexes before export")
	flag.BoolVar(&o.DisableCalcHeader, "disable-calc-header", false, "Turn off spreadsheet page headers (Calc prints the sheet name, a CSV's file name)")
	flag.BoolVar(&o.ShowTrackedChanges, "show-tracked-changes", false, "Export tracked changes as marked up instead of accepted")
	flag.BoolVar(&o.HideDocumentFolder, "hide-document-folder", false, "Print the name of the file alone in the fields that show its path, and nothing in those that show its folder")

	// Page content.
	flag.StringVar(&o.PageRanges, "page-ranges", defaults.PageRanges, "Page ranges to export (e.g., \"1-3,5\")")
	flag.BoolVar(&o.SkipEmptyPages, "skip-empty-pages", defaults.SkipEmptyPages, "Omit empty pages")
	flag.BoolVar(&o.SinglePageSheets, "single-page-sheets", defaults.SinglePageSheets, "Print each sheet on a single page")
	flag.Func("sheet", "Print only the sheet with that `name`, hidden or not; repeat it for more sheets (default: every visible sheet)", func(name string) error {
		o.Sheets = append(o.Sheets, name)
		return nil
	})
	flag.Func("sheet-number", "Print only the sheet with that `number`, from 1, hidden sheets counted; repeat it for more sheets", func(value string) error {
		n, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("parse integer: %w", err)
		}

		o.SheetNumbers = append(o.SheetNumbers, n)

		return nil
	})
	flag.BoolVar(&o.ExportHiddenSheets, "export-hidden-sheets", defaults.ExportHiddenSheets, "Print the hidden sheets too")

	// Image handling.
	flag.BoolVar(&o.LosslessImageCompression, "lossless-image-compression", defaults.LosslessImageCompression, "Use lossless image compression")
	flag.IntVar(&o.Quality, "quality", defaults.Quality, "JPEG compression quality (1-100)")
	flag.BoolVar(&o.ReduceImageResolution, "reduce-image-resolution", defaults.ReduceImageResolution, "Downscale images")
	flag.IntVar(&o.MaxImageResolution, "max-image-resolution", defaults.MaxImageResolution, "Target DPI for image downscaling")

	// Form fields.
	flag.BoolVar(&o.ExportFormFields, "export-form-fields", defaults.ExportFormFields, "Preserve PDF form fields")
	flag.BoolVar(&o.AllowDuplicateFieldNames, "allow-duplicate-field-names", defaults.AllowDuplicateFieldNames, "Allow duplicate form field names")

	// Bookmarks and links.
	flag.BoolVar(&o.ExportBookmarks, "export-bookmarks", defaults.ExportBookmarks, "Include bookmarks")
	flag.BoolVar(&o.ExportBookmarksToPdfDestination, "export-bookmarks-to-pdf-destination", defaults.ExportBookmarksToPdfDestination, "Export bookmarks as named destinations")
	flag.BoolVar(&o.ConvertOooTargetToPdfTarget, "convert-ooo-target-to-pdf-target", defaults.ConvertOooTargetToPdfTarget, "Convert internal links to PDF targets")
	flag.BoolVar(&o.ExportLinksRelativeFsys, "export-links-relative-fsys", defaults.ExportLinksRelativeFsys, "Export filesystem links as relative")

	// Notes and annotations.
	flag.BoolVar(&o.ExportNotes, "export-notes", defaults.ExportNotes, "Include notes")
	flag.BoolVar(&o.ExportNotesPages, "export-notes-pages", defaults.ExportNotesPages, "Export notes pages")
	flag.BoolVar(&o.ExportOnlyNotesPages, "export-only-notes-pages", defaults.ExportOnlyNotesPages, "Export only notes pages")
	flag.BoolVar(&o.ExportNotesInMargin, "export-notes-in-margin", defaults.ExportNotesInMargin, "Place notes in margin")

	// Presentation-specific.
	flag.BoolVar(&o.ExportHiddenSlides, "export-hidden-slides", defaults.ExportHiddenSlides, "Include hidden slides")
	flag.BoolVar(&o.UseTransitionEffects, "use-transition-effects", defaults.UseTransitionEffects, "Enable slide transitions")

	// Placeholders and streams.
	flag.BoolVar(&o.ExportPlaceholders, "export-placeholders", defaults.ExportPlaceholders, "Export placeholder fields")
	flag.BoolVar(&o.AddOriginalDocumentAsStream, "add-original-document-as-stream", defaults.AddOriginalDocumentAsStream, "Embed source document")

	// PDF standards.
	flag.IntVar(&o.PDFVersion, "pdf-version", defaults.PDFVersion, "PDF version (0=standard, 1=PDF/A-1b, 2=PDF/A-2b, 3=PDF/A-3b, 4=PDF/A-4)")
	flag.BoolVar(&o.PDFUniversalAccess, "pdf-universal-access", defaults.PDFUniversalAccess, "Enable PDF/UA compliance (implies --tagged-pdf)")
	flag.BoolVar(&o.TaggedPdf, "tagged-pdf", defaults.TaggedPdf, "Write a tagged PDF")
	flag.BoolVar(&o.EmbedStandardFonts, "embed-standard-fonts", defaults.EmbedStandardFonts, "Embed the 14 standard PDF fonts")

	// Watermark.
	flag.StringVar(&o.NativeWatermarkText, "native-watermark-text", defaults.NativeWatermarkText, "Watermark text drawn once across each page")
	flag.Func("native-watermark-color", "Watermark color as a `0xRRGGBB` integer (unset=LibreOffice default, 0=black)", setOptionalInt(&o.NativeWatermarkColor))
	flag.IntVar(&o.NativeWatermarkFontHeight, "native-watermark-font-height", defaults.NativeWatermarkFontHeight, "Watermark font height in points (0=fit the page)")
	flag.Func("native-watermark-rotate-angle", "Watermark rotation in `tenths` of a degree (unset=LibreOffice default, 0=horizontal)", setOptionalInt(&o.NativeWatermarkRotateAngle))
	flag.StringVar(&o.NativeWatermarkFontName, "native-watermark-font-name", defaults.NativeWatermarkFontName, "Watermark font name (empty=LibreOffice default)")
	flag.StringVar(&o.NativeTiledWatermarkText, "native-tiled-watermark-text", defaults.NativeTiledWatermarkText, "Watermark text tiled over each page")

	// Viewer preferences.
	flag.IntVar(&o.InitialView, "initial-view", defaults.InitialView, "Initial view mode (0=default, 1=bookmarks, 2=thumbnails)")
	flag.IntVar(&o.InitialPage, "initial-page", defaults.InitialPage, "Page displayed on open")
	flag.IntVar(&o.Magnification, "magnification", defaults.Magnification, "Default magnification mode")
	flag.IntVar(&o.Zoom, "zoom", defaults.Zoom, "Default zoom percentage")
	flag.IntVar(&o.PageLayout, "page-layout", defaults.PageLayout, "Page layout (0=default, 1=SinglePage, 2=OneColumn, 3=TwoColumnRight; other values=default)")
	flag.BoolVar(&o.FirstPageOnLeft, "first-page-on-left", defaults.FirstPageOnLeft, "No effect: LibreOffice resets it")
	flag.BoolVar(&o.ResizeWindowToInitialPage, "resize-window-to-initial-page", defaults.ResizeWindowToInitialPage, "Resize viewer to first page")
	flag.BoolVar(&o.CenterWindow, "center-window", defaults.CenterWindow, "Center viewer window")
	flag.BoolVar(&o.OpenInFullScreenMode, "open-in-full-screen-mode", defaults.OpenInFullScreenMode, "Open in full-screen mode")
	flag.BoolVar(&o.DisplayPDFDocumentTitle, "display-pdf-document-title", defaults.DisplayPDFDocumentTitle, "Show document title in title bar")
	flag.BoolVar(&o.HideViewerMenubar, "hide-viewer-menubar", defaults.HideViewerMenubar, "Hide menu bar")
	flag.BoolVar(&o.HideViewerToolbar, "hide-viewer-toolbar", defaults.HideViewerToolbar, "Hide toolbar")
	flag.BoolVar(&o.HideViewerWindowControls, "hide-viewer-window-controls", defaults.HideViewerWindowControls, "Hide window controls")
	flag.IntVar(&o.OpenBookmarkLevels, "open-bookmark-levels", defaults.OpenBookmarkLevels, "Bookmark levels shown (-1=all)")

	return opts
}

// setOptionalInt returns a [flag.Func] setter that points dst at the parsed
// value, so a flag left off the command line keeps dst nil. It parses like
// [flag.IntVar], hexadecimal included.
func setOptionalInt(dst **int) func(string) error {
	return func(s string) error {
		v, err := strconv.ParseInt(s, 0, strconv.IntSize)
		if err != nil {
			return fmt.Errorf("parse integer: %w", err)
		}

		*dst = new(int(v))

		return nil
	}
}

// setOptionalBool returns a [flag.BoolFunc] setter that points dst at the
// parsed value, as [setOptionalInt] does for an integer.
func setOptionalBool(dst **bool) func(string) error {
	return func(s string) error {
		v, err := strconv.ParseBool(s)
		if err != nil {
			return fmt.Errorf("parse boolean: %w", err)
		}

		*dst = new(v)

		return nil
	}
}

// initOffice loads LibreOffice against the --user-profile-path directory when
// set, so the caller can seed it with settings such as registrymodifications.xcu
// beforehand, or against a private temporary profile otherwise.
func initOffice(opts *cliOptions) (*lok.Office, error) {
	if opts.userProfilePath != "" {
		return lok.InitWithUserProfile(opts.programPath, opts.userProfilePath)
	}

	return lok.Init(opts.programPath)
}

func runOnce(opts *cliOptions) int {
	if opts.inputPath == "" || opts.outputPath == "" {
		fmt.Fprintln(os.Stderr, "error: --input-path and --output-path are required")
		flag.Usage()
		return exitError
	}

	office, err := initOffice(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return exitError
	}

	// Skip office.Close() to avoid LibreOffice signal handler conflict with
	// Go's runtime on process exit.

	report, err := lok.Convert(office, opts.inputPath, opts.outputPath, opts.lokOpts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return exitError
	}

	if len(report.FontsMissing) > 0 {
		fmt.Fprintf(os.Stderr, "warning: fonts missing: %s\n", strings.Join(report.FontsMissing, ", "))
	}

	return exitSuccess
}

// longRunningRequest is the JSON schema for stdin requests in long-running mode.
type longRunningRequest struct {
	InputPath  string `json:"inputPath"`
	OutputPath string `json:"outputPath"`
	// CountPages answers with pageCount and hiddenSlides without exporting:
	// outputPath is then not needed. See [lok.CountPages].
	CountPages bool `json:"countPages,omitempty"`

	// All Options fields are optional overrides.
	Password                        *string `json:"password,omitempty"` //nolint:gosec // document open password, not a credential
	EnableMacros                    *bool   `json:"enableMacros,omitempty"`
	FilterOptions                   *string `json:"filterOptions,omitempty"`
	CSVSeparators                   *string `json:"csvSeparators,omitempty"`
	CSVAsText                       *bool   `json:"csvAsText,omitempty"`
	Locale                          *string `json:"locale,omitempty"`
	Landscape                       *bool   `json:"landscape,omitempty"`
	PaperFormat                     *int    `json:"paperFormat,omitempty"`
	PaperWidth                      *int    `json:"paperWidth,omitempty"`
	PaperHeight                     *int    `json:"paperHeight,omitempty"`
	KeepPageOrientation             *bool   `json:"keepPageOrientation,omitempty"`
	MarginTop                       *int    `json:"marginTop,omitempty"`
	MarginRight                     *int    `json:"marginRight,omitempty"`
	MarginBottom                    *int    `json:"marginBottom,omitempty"`
	MarginLeft                      *int    `json:"marginLeft,omitempty"`
	FitToPagesWide                  *int    `json:"fitToPagesWide,omitempty"`
	FitToPagesTall                  *int    `json:"fitToPagesTall,omitempty"`
	RepeatRows                      *int    `json:"repeatRows,omitempty"`
	PrintGridlines                  *bool   `json:"printGridlines,omitempty"`
	PrintHeadings                   *bool   `json:"printHeadings,omitempty"`
	Recalculate                     *bool   `json:"recalculate,omitempty"`
	UpdateIndexes                   *bool   `json:"updateIndexes,omitempty"`
	DisableCalcHeader               *bool   `json:"disableCalcHeader,omitempty"`
	ShowTrackedChanges              *bool   `json:"showTrackedChanges,omitempty"`
	HideDocumentFolder              *bool   `json:"hideDocumentFolder,omitempty"`
	PageRanges                      *string `json:"pageRanges,omitempty"`
	Quality                         *int    `json:"quality,omitempty"`
	LosslessImageCompression        *bool   `json:"losslessImageCompression,omitempty"`
	ReduceImageResolution           *bool   `json:"reduceImageResolution,omitempty"`
	MaxImageResolution              *int    `json:"maxImageResolution,omitempty"`
	ExportFormFields                *bool   `json:"exportFormFields,omitempty"`
	AllowDuplicateFieldNames        *bool   `json:"allowDuplicateFieldNames,omitempty"`
	ExportBookmarks                 *bool   `json:"exportBookmarks,omitempty"`
	ExportBookmarksToPdfDestination *bool   `json:"exportBookmarksToPdfDestination,omitempty"`
	ExportPlaceholders              *bool   `json:"exportPlaceholders,omitempty"`
	ExportNotes                     *bool   `json:"exportNotes,omitempty"`
	ExportNotesPages                *bool   `json:"exportNotesPages,omitempty"`
	ExportOnlyNotesPages            *bool   `json:"exportOnlyNotesPages,omitempty"`
	ExportNotesInMargin             *bool   `json:"exportNotesInMargin,omitempty"`
	ConvertOooTargetToPdfTarget     *bool   `json:"convertOooTargetToPdfTarget,omitempty"`
	ExportLinksRelativeFsys         *bool   `json:"exportLinksRelativeFsys,omitempty"`
	ExportHiddenSlides              *bool   `json:"exportHiddenSlides,omitempty"`
	SkipEmptyPages                  *bool   `json:"skipEmptyPages,omitempty"`
	AddOriginalDocumentAsStream     *bool   `json:"addOriginalDocumentAsStream,omitempty"`
	SinglePageSheets                *bool   `json:"singlePageSheets,omitempty"`
	ExportHiddenSheets              *bool   `json:"exportHiddenSheets,omitempty"`
	PDFVersion                      *int    `json:"pdfVersion,omitempty"`
	PDFUniversalAccess              *bool   `json:"pdfUniversalAccess,omitempty"`
	TaggedPdf                       *bool   `json:"taggedPdf,omitempty"`
	EmbedStandardFonts              *bool   `json:"embedStandardFonts,omitempty"`
	NativeWatermarkText             *string `json:"nativeWatermarkText,omitempty"`
	NativeWatermarkColor            *int    `json:"nativeWatermarkColor,omitempty"`
	NativeWatermarkFontHeight       *int    `json:"nativeWatermarkFontHeight,omitempty"`
	NativeWatermarkRotateAngle      *int    `json:"nativeWatermarkRotateAngle,omitempty"`
	NativeWatermarkFontName         *string `json:"nativeWatermarkFontName,omitempty"`
	NativeTiledWatermarkText        *string `json:"nativeTiledWatermarkText,omitempty"`
	UseTransitionEffects            *bool   `json:"useTransitionEffects,omitempty"`
	OpenBookmarkLevels              *int    `json:"openBookmarkLevels,omitempty"`
	InitialView                     *int    `json:"initialView,omitempty"`
	InitialPage                     *int    `json:"initialPage,omitempty"`
	Magnification                   *int    `json:"magnification,omitempty"`
	Zoom                            *int    `json:"zoom,omitempty"`
	PageLayout                      *int    `json:"pageLayout,omitempty"`
	FirstPageOnLeft                 *bool   `json:"firstPageOnLeft,omitempty"`
	ResizeWindowToInitialPage       *bool   `json:"resizeWindowToInitialPage,omitempty"`
	CenterWindow                    *bool   `json:"centerWindow,omitempty"`
	OpenInFullScreenMode            *bool   `json:"openInFullScreenMode,omitempty"`
	DisplayPDFDocumentTitle         *bool   `json:"displayPDFDocumentTitle,omitempty"`
	HideViewerMenubar               *bool   `json:"hideViewerMenubar,omitempty"`
	HideViewerToolbar               *bool   `json:"hideViewerToolbar,omitempty"`
	HideViewerWindowControls        *bool   `json:"hideViewerWindowControls,omitempty"`

	Sheets       []string `json:"sheets,omitempty"`
	SheetNumbers []int    `json:"sheetNumbers,omitempty"`
}

// longRunningResponse is the JSON schema for stdout responses. Code classifies
// a failure so callers need not parse Error.
type longRunningResponse struct {
	Success bool   `json:"success"`
	Code    string `json:"code,omitempty"`
	Error   string `json:"error,omitempty"`
	// FontsMissing lists the font families LibreOffice drew with another
	// font. See [lok.Report].
	FontsMissing []string `json:"fontsMissing,omitempty"`
	// PageCount and HiddenSlides describe the pages PageRanges numbers. See
	// [lok.Report].
	PageCount    int   `json:"pageCount,omitempty"`
	HiddenSlides []int `json:"hiddenSlides,omitempty"`
}

// Failure codes of a long-running response.
const (
	codeInvalidRequest  = "invalid_request"
	codeInvalidPassword = "invalid_password"
	codeMarginsTooLarge = "margins_too_large"
	codeUnknownSheet    = "unknown_sheet"
	codeRowsTooLarge    = "repeat_rows_too_large"
	codeLoadFailed      = "load_failed"
	codeSaveFailed      = "save_failed"
	codeOfficeDestroyed = "office_destroyed"
	codePanic           = "panic"
	codeUnknown         = "unknown"
)

// failure builds the response for a failed conversion, most specific code
// first: a password failure is also a load failure.
func failure(err error) longRunningResponse {
	code := codeUnknown

	switch {
	case errors.Is(err, lok.ErrInvalidLocale), errors.Is(err, lok.ErrInvalidCSVOptions), errors.Is(err, lok.ErrInvalidPageSetup):
		code = codeInvalidRequest
	case errors.Is(err, lok.ErrMarginsTooLarge):
		code = codeMarginsTooLarge
	case errors.Is(err, lok.ErrUnknownSheet):
		code = codeUnknownSheet
	case errors.Is(err, lok.ErrRepeatRowsTooLarge):
		code = codeRowsTooLarge
	case errors.Is(err, lok.ErrInvalidPassword):
		code = codeInvalidPassword
	case errors.Is(err, lok.ErrLoadFailed):
		code = codeLoadFailed
	case errors.Is(err, lok.ErrSaveFailed):
		code = codeSaveFailed
	case errors.Is(err, lok.ErrOfficeDestroyed):
		code = codeOfficeDestroyed
	}

	return longRunningResponse{Code: code, Error: err.Error()}
}

func runLongRunning(opts *cliOptions) int {
	adoptOrphans()

	office, err := initOffice(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return exitError
	}

	enc := json.NewEncoder(os.Stdout)

	// Read line-delimited requests with a growable reader rather than a
	// bufio.Scanner, so an oversized request cannot terminate the server.
	reader := bufio.NewReaderSize(os.Stdin, 1024*1024)

	for {
		line, readErr := reader.ReadBytes('\n')

		if len(bytes.TrimSpace(line)) > 0 {
			// An Encode error means stdout is broken, which leaves nothing to
			// report to. Drop it and keep serving requests.
			_ = enc.Encode(processRequest(office, line))
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return exitSuccess
			}

			fmt.Fprintf(os.Stderr, "error reading stdin: %v\n", readErr)
			return exitError
		}
	}
}

// processRequest converts a single long-running request. It recovers from Go
// panics so a single malformed or failing request cannot bring down the server.
// A native LibreOffice crash (a segfault inside CGO) still terminates the
// process and cannot be recovered here.
func processRequest(office *lok.Office, line []byte) (resp longRunningResponse) {
	defer func() {
		if r := recover(); r != nil {
			resp = longRunningResponse{Code: codePanic, Error: fmt.Sprintf("panic during conversion: %v", r)}
		}
	}()

	var req longRunningRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return longRunningResponse{Code: codeInvalidRequest, Error: fmt.Sprintf("invalid JSON: %v", err)}
	}

	if req.InputPath == "" || (req.OutputPath == "" && !req.CountPages) {
		return longRunningResponse{Code: codeInvalidRequest, Error: "inputPath is required, and outputPath unless countPages is true"}
	}

	var report lok.Report
	var err error
	if req.CountPages {
		report, err = lok.CountPages(office, req.InputPath, buildOptsFromRequest(req))
	} else {
		report, err = lok.Convert(office, req.InputPath, req.OutputPath, buildOptsFromRequest(req))
	}

	// Hand back what the conversion freed, so the next one starts from what
	// LibreOffice holds idle rather than from this one's peak.
	office.TrimMemory(trimTarget)

	if err != nil {
		return failure(err)
	}

	return longRunningResponse{
		Success:      true,
		FontsMissing: report.FontsMissing,
		PageCount:    report.PageCount,
		HiddenSlides: report.HiddenSlides,
	}
}

func buildOptsFromRequest(req longRunningRequest) lok.Options {
	opts := lok.DefaultOptions()

	// Helper to apply optional overrides.
	setBool := func(dst *bool, src *bool) {
		if src != nil {
			*dst = *src
		}
	}
	setInt := func(dst *int, src *int) {
		if src != nil {
			*dst = *src
		}
	}
	setString := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}

	// Load options.
	setString(&opts.Password, req.Password)
	setBool(&opts.EnableMacros, req.EnableMacros)
	setString(&opts.FilterOptions, req.FilterOptions)
	setString(&opts.CSVSeparators, req.CSVSeparators)
	setBool(&opts.CSVAsText, req.CSVAsText)
	setString(&opts.Locale, req.Locale)

	// Printer descriptor.
	setBool(&opts.Landscape, req.Landscape)
	if req.PaperFormat != nil {
		opts.PaperFormat = lok.PaperFormat(*req.PaperFormat)
	}
	setInt(&opts.PaperWidth, req.PaperWidth)
	setInt(&opts.PaperHeight, req.PaperHeight)
	setBool(&opts.KeepPageOrientation, req.KeepPageOrientation)
	opts.MarginTop = req.MarginTop
	opts.MarginRight = req.MarginRight
	opts.MarginBottom = req.MarginBottom
	opts.MarginLeft = req.MarginLeft
	opts.FitToPagesWide = req.FitToPagesWide
	opts.FitToPagesTall = req.FitToPagesTall
	opts.RepeatRows = req.RepeatRows
	opts.PrintGridlines = req.PrintGridlines
	opts.PrintHeadings = req.PrintHeadings
	setBool(&opts.Recalculate, req.Recalculate)

	// Document commands.
	setBool(&opts.UpdateIndexes, req.UpdateIndexes)
	setBool(&opts.DisableCalcHeader, req.DisableCalcHeader)
	setBool(&opts.ShowTrackedChanges, req.ShowTrackedChanges)
	setBool(&opts.HideDocumentFolder, req.HideDocumentFolder)

	// Filter options.
	setString(&opts.PageRanges, req.PageRanges)
	setInt(&opts.Quality, req.Quality)
	setBool(&opts.LosslessImageCompression, req.LosslessImageCompression)
	setBool(&opts.ReduceImageResolution, req.ReduceImageResolution)
	setInt(&opts.MaxImageResolution, req.MaxImageResolution)
	setBool(&opts.ExportFormFields, req.ExportFormFields)
	setBool(&opts.AllowDuplicateFieldNames, req.AllowDuplicateFieldNames)
	setBool(&opts.ExportBookmarks, req.ExportBookmarks)
	setBool(&opts.ExportBookmarksToPdfDestination, req.ExportBookmarksToPdfDestination)
	setBool(&opts.ExportPlaceholders, req.ExportPlaceholders)
	setBool(&opts.ExportNotes, req.ExportNotes)
	setBool(&opts.ExportNotesPages, req.ExportNotesPages)
	setBool(&opts.ExportOnlyNotesPages, req.ExportOnlyNotesPages)
	setBool(&opts.ExportNotesInMargin, req.ExportNotesInMargin)
	setBool(&opts.ConvertOooTargetToPdfTarget, req.ConvertOooTargetToPdfTarget)
	setBool(&opts.ExportLinksRelativeFsys, req.ExportLinksRelativeFsys)
	setBool(&opts.ExportHiddenSlides, req.ExportHiddenSlides)
	setBool(&opts.SkipEmptyPages, req.SkipEmptyPages)
	setBool(&opts.AddOriginalDocumentAsStream, req.AddOriginalDocumentAsStream)
	setBool(&opts.SinglePageSheets, req.SinglePageSheets)
	opts.Sheets = req.Sheets
	opts.SheetNumbers = req.SheetNumbers
	setBool(&opts.ExportHiddenSheets, req.ExportHiddenSheets)
	setInt(&opts.PDFVersion, req.PDFVersion)
	setBool(&opts.PDFUniversalAccess, req.PDFUniversalAccess)
	setBool(&opts.TaggedPdf, req.TaggedPdf)
	setBool(&opts.EmbedStandardFonts, req.EmbedStandardFonts)
	setString(&opts.NativeWatermarkText, req.NativeWatermarkText)
	opts.NativeWatermarkColor = req.NativeWatermarkColor
	setInt(&opts.NativeWatermarkFontHeight, req.NativeWatermarkFontHeight)
	opts.NativeWatermarkRotateAngle = req.NativeWatermarkRotateAngle
	setString(&opts.NativeWatermarkFontName, req.NativeWatermarkFontName)
	setString(&opts.NativeTiledWatermarkText, req.NativeTiledWatermarkText)
	setBool(&opts.UseTransitionEffects, req.UseTransitionEffects)
	setInt(&opts.OpenBookmarkLevels, req.OpenBookmarkLevels)
	setInt(&opts.InitialView, req.InitialView)
	setInt(&opts.InitialPage, req.InitialPage)
	setInt(&opts.Magnification, req.Magnification)
	setInt(&opts.Zoom, req.Zoom)
	setInt(&opts.PageLayout, req.PageLayout)
	setBool(&opts.FirstPageOnLeft, req.FirstPageOnLeft)
	setBool(&opts.ResizeWindowToInitialPage, req.ResizeWindowToInitialPage)
	setBool(&opts.CenterWindow, req.CenterWindow)
	setBool(&opts.OpenInFullScreenMode, req.OpenInFullScreenMode)
	setBool(&opts.DisplayPDFDocumentTitle, req.DisplayPDFDocumentTitle)
	setBool(&opts.HideViewerMenubar, req.HideViewerMenubar)
	setBool(&opts.HideViewerToolbar, req.HideViewerToolbar)
	setBool(&opts.HideViewerWindowControls, req.HideViewerWindowControls)

	return opts
}
