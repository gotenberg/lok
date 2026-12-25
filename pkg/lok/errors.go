package lok

import "errors"

// Sentinel errors for LibreOfficeKit operations.
var (
	// ErrInitFailed indicates that LibreOfficeKit could not be initialized.
	ErrInitFailed = errors.New("failed to initialize LibreOfficeKit")

	// ErrLoadFailed indicates that a document could not be loaded.
	ErrLoadFailed = errors.New("failed to load document")

	// ErrInvalidPassword indicates that LibreOffice rejected the password
	// given for an encrypted document. It is returned wrapped together with
	// [ErrLoadFailed]. Without a password, loading an encrypted document
	// fails with [ErrLoadFailed] alone: the load runs in batch mode, which
	// never asks for a password.
	ErrInvalidPassword = errors.New("wrong document password")

	// ErrInvalidLocale indicates that [Options.Locale] is not a language tag
	// lok accepts.
	ErrInvalidLocale = errors.New("invalid locale")

	// ErrInvalidCSVOptions indicates that [Options.CSVSeparators] holds a
	// character that cannot separate fields, or that [Options.FilterOptions] is
	// combined with the CSV options it replaces.
	ErrInvalidCSVOptions = errors.New("invalid CSV options")

	// ErrInvalidPageSetup indicates that a margin, a fit or a number of rows to
	// repeat of [Options] is out of range, or that a fit, these rows, the grid or
	// the headings are combined with [Options.SinglePageSheets].
	ErrInvalidPageSetup = errors.New("invalid page setup")

	// ErrMarginsTooLarge indicates that the margins of [Options] leave no room
	// for the content on a page of the document.
	ErrMarginsTooLarge = errors.New("margins too large")

	// ErrUnknownSheet indicates that the workbook has no sheet of a name or a
	// number that [Options] selects.
	ErrUnknownSheet = errors.New("unknown sheet")

	// ErrRepeatRowsTooLarge indicates that the rows [Options.RepeatRows] repeats
	// leave no room on a page for another row of a sheet.
	ErrRepeatRowsTooLarge = errors.New("repeated rows too large")

	// ErrSaveFailed indicates that a document could not be saved.
	ErrSaveFailed = errors.New("failed to save document")

	// ErrOfficeDestroyed indicates the [Office] instance has already been
	// destroyed.
	ErrOfficeDestroyed = errors.New("office instance has been destroyed")

	// ErrDocumentDestroyed indicates the [Document] has already been destroyed.
	ErrDocumentDestroyed = errors.New("document has been destroyed")
)
