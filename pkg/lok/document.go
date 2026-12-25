package lok

import (
	"encoding/json"
	"fmt"

	"github.com/gotenberg/lok/pkg/lok/internal/cgo"
)

// Document wraps a LibreOfficeKit document handle for format conversion and
// manipulation. Close the document when no longer needed to release resources.
//
// Every Document call runs under the parent [Office] mutex, so Document and
// Office calls never run concurrently against the shared LibreOfficeKit
// instance, and a concurrent [Document.Close] makes other calls return
// [ErrDocumentDestroyed] rather than use a freed handle. A sequence of calls
// (load, save, close) is not atomic: serializing it is the caller's
// responsibility.
type Document struct {
	internal *cgo.Document
	office   *Office
	closed   bool
}

// Close destroys the document handle and releases resources.
// Close is idempotent: calling it more than once has no effect.
func (d *Document) Close() {
	d.office.mu.Lock()
	defer d.office.mu.Unlock()

	// closed is read under the lock so a Close racing another call can never
	// free the handle that call is about to use.
	if d.closed {
		return
	}

	// Destroying the office invalidates its documents, so skip the C call when
	// the office is already gone to avoid a use-after-free.
	if !d.office.closed {
		d.internal.Destroy()
	}

	d.closed = true
}

// SaveAs exports the document to the given path in the specified format.
// Returns [ErrDocumentDestroyed] if the document has been closed,
// [ErrOfficeDestroyed] if the office has been closed, or [ErrSaveFailed] if the
// export fails.
func (d *Document) SaveAs(path, format, filterOptions string) error {
	d.office.mu.Lock()
	defer d.office.mu.Unlock()

	if d.closed {
		return ErrDocumentDestroyed
	}

	if d.office.closed {
		return ErrOfficeDestroyed
	}

	err := d.internal.SaveAs(documentURL(path), format, filterOptions)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSaveFailed, err)
	}

	return nil
}

// Type returns the [DocumentType] of the loaded document. Returns an invalid
// type (one where [DocumentType.IsValid] reports false) if the document or
// office has been closed.
func (d *Document) Type() DocumentType {
	d.office.mu.Lock()
	defer d.office.mu.Unlock()

	if d.closed {
		return DocumentType(-1)
	}

	if d.office.closed {
		return DocumentType(-1)
	}

	return DocumentType(d.internal.GetType())
}

// pages returns the part count of the loaded document, pages for a text
// document, slides or drawing pages otherwise, sheets for a spreadsheet, and
// the 1-based numbers of its hidden slides. It returns 0 and nil for a closed
// document.
func (d *Document) pages() (count int, hidden []int) {
	d.office.mu.Lock()
	defer d.office.mu.Unlock()

	if d.closed || d.office.closed {
		return 0, nil
	}

	count = max(d.internal.GetParts(), 0)

	if DocumentType(d.internal.GetType()) != PresentationDocument {
		return count, nil
	}

	for part := range count {
		if _, visible := d.partInfo(part); !visible {
			hidden = append(hidden, part+1)
		}
	}

	return count, hidden
}

// sheets returns the sheets of the loaded document, none unless it is a
// spreadsheet.
func (d *Document) sheets() []sheet {
	d.office.mu.Lock()
	defer d.office.mu.Unlock()

	if d.closed || d.office.closed || DocumentType(d.internal.GetType()) != SpreadsheetDocument {
		return nil
	}

	sheets := make([]sheet, max(d.internal.GetParts(), 0))
	for i := range sheets {
		name, visible := d.partInfo(i)
		sheets[i] = sheet{name: name, hidden: !visible}
	}

	return sheets
}

// partInfo returns the name of a part, a sheet or a slide, and whether it is
// visible, as a part LibreOffice does not describe is. The caller holds the
// office's mutex.
func (d *Document) partInfo(part int) (name string, visible bool) {
	var info struct {
		Name    string `json:"name"`
		Visible any    `json:"visible"`
	}

	err := json.Unmarshal([]byte(d.internal.GetPartInfo(part)), &info)
	if err != nil {
		return "", true
	}

	return info.Name, fmt.Sprint(info.Visible) != "0" && info.Visible != false
}

// IsClosed reports whether the document has been destroyed.
func (d *Document) IsClosed() bool {
	d.office.mu.Lock()
	defer d.office.mu.Unlock()

	return d.closed
}
