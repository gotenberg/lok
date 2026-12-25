package lok

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gotenberg/lok/pkg/lok/internal/cgo"
	"github.com/gotenberg/lok/pkg/lok/internal/profile"
)

// Office wraps a LibreOfficeKit instance for document conversion.
//
// All CGO calls are serialized with an internal mutex, including calls made
// through [Document] handles obtained from this Office. Individual calls are
// therefore safe across goroutines. A full conversion workflow (load,
// configure, save, close) is not atomic, so the caller must hold its own
// higher-level lock to serialize an entire sequence, for example concurrent
// calls to [Convert] or [Lifecycle.Convert] on the same Office.
type Office struct {
	mu             sync.Mutex
	internal       *cgo.Office
	closed         bool
	managedProfile string

	// profileDir is the absolute path of the user profile, where the
	// preparation macro writes its report.
	profileDir string

	// localeSet reports that the process locale may differ from the system
	// locale: LibreOfficeKit sets it to en-US at startup, and on every load
	// with a Language option.
	localeSet bool
}

// Environment variables the preparation macro reads.
const (
	geometryEnv      = "LOK_GEOM"
	updateIndexesEnv = "LOK_UPDATE_INDEXES"
	calcHeaderEnv    = "LOK_DISABLE_CALC_HEADER"
	showChangesEnv   = "LOK_SHOW_CHANGES"
	hideFolderEnv    = "LOK_HIDE_FOLDER"
	marginsEnv       = "LOK_MARGINS"
	fitToPagesEnv    = "LOK_FIT_TO_PAGES"
	sheetsEnv        = "LOK_SHEETS"
	singlePagesEnv   = "LOK_SINGLE_PAGES"
	embedsEnv        = "LOK_EMBEDS_DOCUMENT"
	slidesEnv        = "LOK_SLIDES"
	countPagesEnv    = "LOK_COUNT_PAGES"
	sheetSetupEnv    = "LOK_SHEET_SETUP"
	keptResultsEnv   = "LOK_KEPT_RESULTS"
	pageSetupEnv     = "LOK_PAGE_SETUP_REPORT"
)

// fontMappingsEnv names the file the font-tracking macro writes its recording
// to.
const fontMappingsEnv = "LOK_FONT_MAPPINGS"

// preparation lists the document changes the preparation macro applies before
// export. margins, fitToPages, sheetSetup, sheets and slides are the parameters
// [marginsParameter], [fitToPagesParameter], [sheetSetupParameter],
// [sheetsParameter] and [slidesParameter] return; empty ones keep the
// document's own. keptResults is the one of a [lostResultsError].
type preparation struct {
	geometry          geometry
	updateIndexes     bool
	disableCalcHeader bool
	showChanges       bool
	hideFolder        bool
	margins           string
	fitToPages        string
	sheetSetup        string
	keptResults       string
	sheets            string
	singlePageSheets  bool
	embedsDocument    bool
	slides            string

	// countPages asks for [pageSetup.pages].
	countPages bool
}

// Init loads LibreOffice from the given program directory and returns an
// [Office] ready for document operations. The programPath must point to the
// LibreOffice program directory (e.g., "/usr/lib/libreoffice/program").
//
// Init creates a private user profile and installs the geometry macro into it.
// The profile is removed by [Office.Close].
func Init(programPath string) (*Office, error) {
	if programPath == "" {
		return nil, fmt.Errorf("%w: program path must not be empty", ErrInitFailed)
	}

	profileDir, err := os.MkdirTemp("", "lok-profile-")
	if err != nil {
		return nil, fmt.Errorf("%w: creating profile: %w", ErrInitFailed, err)
	}

	internal, err := initWithProfile(programPath, profileDir)
	if err != nil {
		_ = os.RemoveAll(profileDir)
		return nil, err
	}

	return &Office{internal: internal, managedProfile: profileDir, profileDir: profileDir, localeSet: true}, nil
}

// InitWithUserProfile loads LibreOffice with a custom user profile directory.
// The profilePath isolates LibreOffice settings and caches per instance.
// The geometry macro is installed into the profile. The profile is not removed
// by [Office.Close].
func InitWithUserProfile(programPath, profilePath string) (*Office, error) {
	if programPath == "" {
		return nil, fmt.Errorf("%w: program path must not be empty", ErrInitFailed)
	}

	if profilePath == "" {
		return nil, fmt.Errorf("%w: profile path must not be empty", ErrInitFailed)
	}

	internal, err := initWithProfile(programPath, profilePath)
	if err != nil {
		return nil, err
	}

	// The macro does not resolve a relative path.
	profileDir, err := filepath.Abs(profilePath)
	if err != nil {
		return nil, fmt.Errorf("%w: resolving profile path: %w", ErrInitFailed, err)
	}

	return &Office{internal: internal, profileDir: profileDir, localeSet: true}, nil
}

// initWithProfile installs the geometry macro into profileDir and initializes
// LibreOffice against it.
func initWithProfile(programPath, profileDir string) (*cgo.Office, error) {
	if err := profile.Install(programPath, profileDir); err != nil {
		return nil, fmt.Errorf("%w: installing macro: %w", ErrInitFailed, err)
	}

	internal, err := cgo.InitWithUserProfile(programPath, fileURL(profileDir))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInitFailed, err)
	}

	return internal, nil
}

// fileURL converts a filesystem path to a file URL for LibreOfficeKit.
func fileURL(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}

	return (&url.URL{Scheme: "file", Path: abs}).String()
}

// documentURL returns the file URL of path, or path itself when it is a URL.
// LibreOffice takes a path as the text of a URL, where '#', '?' and '%' are not
// part of the name.
func documentURL(path string) string {
	if !filepath.IsAbs(path) && (strings.Contains(path, "://") || strings.HasPrefix(path, "private:")) {
		return path
	}

	return fileURL(path)
}

// Close destroys the LibreOfficeKit instance and releases resources.
// Close is idempotent: calling it more than once has no effect.
//
// Calling Close is optional and often unnecessary. LibreOffice's destroy() has
// been observed to crash the Go runtime during process shutdown because it
// installs signal handlers without SA_ONSTACK. For a short-lived process,
// prefer letting process exit reclaim resources. If Close is required, run with
// GODEBUG=asyncpreemptoff=1.
func (o *Office) Close() {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.closed {
		return
	}

	o.internal.Destroy()
	o.closed = true

	if o.managedProfile != "" {
		_ = os.RemoveAll(o.managedProfile)
	}
}

// prepareDocument runs the preparation macro on the currently loaded
// document. These changes are not reachable through a UNO dispatch in headless
// LibreOfficeKit, so a Basic macro applies them through the UNO API. It returns
// the numbers of the sheets to print on a single page each, none being an
// ordinary export, [ErrMarginsTooLarge] when the margins leave no room on a
// page, and [ErrRepeatRowsTooLarge] when the repeated rows leave none. It
// returns [lostResultsError] for a document to load again.
func (o *Office) prepareDocument(p preparation) (pageSetup, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.closed {
		return pageSetup{}, ErrOfficeDestroyed
	}

	// A macro returns nothing to LibreOfficeKit, so it writes how the page
	// setup went to a file. The profile holds it, as [CountPages] has no output
	// directory.
	var reportPath string
	if p.hideFolder || p.margins != "" || p.fitToPages != "" || p.sheetSetup != "" || p.sheets != "" || p.countPages {
		report, err := os.CreateTemp(o.profileDir, "lok-page-setup-*.txt")
		if err != nil {
			return pageSetup{}, fmt.Errorf("%w: preparing document: %w", ErrSaveFailed, err)
		}

		reportPath = report.Name()
		defer func() { _ = os.Remove(reportPath) }()

		if err := report.Close(); err != nil {
			return pageSetup{}, fmt.Errorf("%w: preparing document: %w", ErrSaveFailed, err)
		}
	}

	// The macro reads its parameters from the environment. Set them only for the
	// duration of the call; this is safe because Office calls are serialized and
	// the macro runs synchronously.
	restore := []func(){
		setEnv(geometryEnv, fmt.Sprintf("%s,%d,%d,%s", macroFlag(p.geometry.landscape), p.geometry.width, p.geometry.height, macroFlag(p.geometry.keepOrientation))),
		setEnv(updateIndexesEnv, macroFlag(p.updateIndexes)),
		setEnv(calcHeaderEnv, macroFlag(p.disableCalcHeader)),
		setEnv(showChangesEnv, macroFlag(p.showChanges)),
		setEnv(hideFolderEnv, macroFlag(p.hideFolder)),
		setEnv(marginsEnv, p.margins),
		setEnv(fitToPagesEnv, p.fitToPages),
		setEnv(sheetSetupEnv, p.sheetSetup),
		setEnv(keptResultsEnv, p.keptResults),
		setEnv(sheetsEnv, p.sheets),
		setEnv(singlePagesEnv, macroFlag(p.singlePageSheets)),
		setEnv(embedsEnv, macroFlag(p.embedsDocument)),
		setEnv(slidesEnv, p.slides),
		setEnv(countPagesEnv, macroFlag(p.countPages)),
		setEnv(pageSetupEnv, reportPath),
	}

	err := o.internal.RunMacro(profile.MacroURL)

	for _, r := range restore {
		r()
	}

	if err != nil {
		return pageSetup{}, fmt.Errorf("%w: preparing document: %w", ErrSaveFailed, err)
	}

	if reportPath == "" {
		return pageSetup{}, nil
	}

	report, err := os.ReadFile(reportPath)
	if err != nil {
		return pageSetup{}, fmt.Errorf("%w: preparing document: %w", ErrSaveFailed, err)
	}

	return readPageSetupReport(string(report))
}

// exportTrackingFonts runs export while LibreOffice records which fonts it
// draws the requested fonts with, and returns the families it had to replace.
// The PDF export lays out every page it writes, while a load lays out only
// part of a document, and none of a spreadsheet. LibreOffice writes the record
// to a file of dir: a file alone, as removing a directory that holds one takes
// the permission to list its parent.
func (o *Office) exportTrackingFonts(dir string, export func() error) ([]string, error) {
	record, err := os.CreateTemp(dir, "lok-fonts-*.txt")
	if err != nil {
		return nil, fmt.Errorf("%w: tracking fonts: %w", ErrSaveFailed, err)
	}

	defer func() { _ = os.Remove(record.Name()) }()

	if err := record.Close(); err != nil {
		return nil, fmt.Errorf("%w: tracking fonts: %w", ErrSaveFailed, err)
	}

	// The macro does not resolve a relative path.
	mappingsPath, err := filepath.Abs(record.Name())
	if err != nil {
		return nil, fmt.Errorf("%w: tracking fonts: %w", ErrSaveFailed, err)
	}

	if err := o.runFontTrackingMacro(profile.StartFontTrackingMacroURL, ""); err != nil {
		return nil, err
	}

	exportErr := export()

	// Stop the recording even after a failed export, so it does not grow
	// until the next load resets it.
	stopErr := o.runFontTrackingMacro(profile.FinishFontTrackingMacroURL, mappingsPath)

	if exportErr != nil {
		return nil, exportErr
	}

	if stopErr != nil {
		return nil, stopErr
	}

	mappings, err := os.ReadFile(mappingsPath)
	if err != nil {
		return nil, fmt.Errorf("%w: reading font mappings: %w", ErrSaveFailed, err)
	}

	return missingFonts(string(mappings)), nil
}

// runFontTrackingMacro runs a font-tracking macro, passing mappingsPath when
// not empty.
func (o *Office) runFontTrackingMacro(macroURL, mappingsPath string) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.closed {
		return ErrOfficeDestroyed
	}

	if mappingsPath != "" {
		// Safe for the same reason as in prepareDocument: Office calls are
		// serialized and the macro runs synchronously.
		defer setEnv(fontMappingsEnv, mappingsPath)()
	}

	if err := o.internal.RunMacro(macroURL); err != nil {
		return fmt.Errorf("%w: tracking fonts: %w", ErrSaveFailed, err)
	}

	return nil
}

// macroFlag renders a boolean as the "1" or "0" the preparation macro reads.
func macroFlag(b bool) string {
	if b {
		return "1"
	}

	return "0"
}

// setEnv sets an environment variable and returns a function that restores its
// previous value.
func setEnv(key, value string) func() {
	prev, had := os.LookupEnv(key)
	_ = os.Setenv(key, value)

	return func() {
		if had {
			_ = os.Setenv(key, prev)
		} else {
			_ = os.Unsetenv(key)
		}
	}
}

// LoadDocument opens a document at the given file path.
// The returned [Document] must be closed by the caller when no longer needed.
//
// Every load keeps the document's macros off unless its options set
// EnableMacrosExecution themselves. See [BuildLoadOptions].
func (o *Office) LoadDocument(path string) (*Document, error) {
	return o.load(path, "", "")
}

// LoadDocumentWithOptions opens a document with additional load options.
// The returned [Document] must be closed by the caller when no longer needed.
//
// A Language option sets the locale of the whole process, and LibreOfficeKit
// keeps it for later loads. A load without one therefore first puts the
// system locale back, the one soffice uses, so that it formats as if no
// earlier load had set a language.
func (o *Office) LoadDocumentWithOptions(path, options string) (*Document, error) {
	return o.load(path, options, "")
}

// LoadDocumentWithPassword opens an encrypted document with additional load
// options, answering LibreOffice's password request with password. Loading
// fails with [ErrLoadFailed] and [ErrInvalidPassword] when the password is
// wrong. LibreOffice asks only
// once per load, so a wrong password never blocks. The returned [Document]
// must be closed by the caller when no longer needed.
//
// Without a password, [Office.LoadDocument] and
// [Office.LoadDocumentWithOptions] fail to load an encrypted document, with
// the same errors.
func (o *Office) LoadDocumentWithPassword(path, options, password string) (*Document, error) {
	return o.load(path, options, password)
}

func (o *Office) load(path, options, password string) (*Document, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.closed {
		return nil, ErrOfficeDestroyed
	}

	// A single load without EnableMacrosExecution disables macros for the
	// whole process since LibreOffice 26.8.2, so that every later conversion
	// fails to run the preparation macro. Options that set it decide for
	// themselves.
	if _, ok := loadParameter(options, "EnableMacrosExecution"); !ok {
		options = strings.TrimSuffix(documentMacrosOff+","+options, ",")
	}

	if _, ok := loadParameter(options, "Language"); ok {
		// LibreOfficeKit applies the language before it opens the file, so it
		// sticks even when the load fails.
		o.localeSet = true
	} else if o.localeSet {
		if err := o.resetLocale(); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrLoadFailed, err)
		}
	}

	doc, err := o.internal.LoadDocument(documentURL(path), options, password)
	if errors.Is(err, cgo.ErrPasswordRejected) {
		return nil, fmt.Errorf("%w: %w", ErrLoadFailed, ErrInvalidPassword)
	}

	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrLoadFailed, err)
	}

	// LibreOffice queues a document's load event instead of firing it, so its
	// macros would run only if something processed the queue before the
	// document closes.
	if documentMacrosRun(options) {
		if err := o.internal.RunMacro(profile.ProcessEventsMacroURL); err != nil {
			doc.Destroy()

			return nil, fmt.Errorf("%w: running the document's load macros: %w", ErrLoadFailed, err)
		}
	}

	return &Document{internal: doc, office: o}, nil
}

// resetLocale puts the system locale back. Emptying the configuration key
// alone leaves the separators and day names of the previous language in
// place: only a load with a Language option resets them. It loads an empty
// spreadsheet with en-US, the language LibreOfficeKit starts with, then
// empties the key, which makes LibreOffice follow the system locale again.
// The caller holds o.mu.
func (o *Office) resetLocale() error {
	doc, err := o.internal.LoadDocument("private:factory/scalc", "Batch=true,"+documentMacrosOff+",Language=en-US", "")
	if err != nil {
		return fmt.Errorf("resetting locale: %w", err)
	}

	doc.Destroy()

	if err := o.internal.RunMacro(profile.ResetLocaleMacroURL); err != nil {
		return fmt.Errorf("resetting locale: %w", err)
	}

	o.localeSet = false

	return nil
}

// TrimMemory asks LibreOffice to release memory. LibreOffice ignores a target
// under 1000, drops its VCL caches from 1000, also hands freed heap memory back
// to the system above 1000, and also joins its threads above 2000 (see
// [Lifecycle]). No-op if the office is closed or trimMemory is unavailable. Use [Office.HasTrimMemory] to detect
// availability.
func (o *Office) TrimMemory(target int) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.closed {
		return
	}

	o.internal.TrimMemory(target)
}

// HasTrimMemory reports whether the loaded LibreOffice supports the trimMemory
// API (LibreOffice 7.6+). When it returns false, [Office.TrimMemory] and the
// [Lifecycle] trim schedule are no-ops, and memory is only reclaimed on process
// exit. Returns false if the office is closed.
func (o *Office) HasTrimMemory() bool {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.closed {
		return false
	}

	return o.internal.HasTrimMemory()
}

// GetVersionInfo returns LibreOffice version information as a JSON string.
func (o *Office) GetVersionInfo() (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.closed {
		return "", ErrOfficeDestroyed
	}

	return o.internal.GetVersionInfo(), nil
}

// IsClosed reports whether the office instance has been destroyed.
func (o *Office) IsClosed() bool {
	o.mu.Lock()
	defer o.mu.Unlock()

	return o.closed
}
