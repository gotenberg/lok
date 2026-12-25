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

	// ErrInvalidPageSetup indicates that a margin or a fit of [Options] is out
	// of range, or that a fit is combined with [Options.SinglePageSheets].
	ErrInvalidPageSetup = errors.New("invalid page setup")

	// ErrMarginsTooLarge indicates that the margins of [Options] leave no room
	// for the content on a page of the document.
	ErrMarginsTooLarge = errors.New("margins too large")

	// ErrUnknownSheet indicates that the workbook has no sheet of a name or a
	// number that [Options] selects.
	ErrUnknownSheet = errors.New("unknown sheet")

	// ErrSaveFailed indicates that a document could not be saved.
	ErrSaveFailed = errors.New("failed to save document")

	// ErrOfficeDestroyed indicates the [Office] instance has already been
	// destroyed.
	ErrOfficeDestroyed = errors.New("office instance has been destroyed")

	// ErrDocumentDestroyed indicates the [Document] has already been destroyed.
	ErrDocumentDestroyed = errors.New("document has been destroyed")
)
