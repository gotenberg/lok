package cgo

/*
#cgo LDFLAGS: -ldl
#include "lokbridge.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// Office wraps a C LoKit handle and the state its document-password callback
// reads.
type Office struct {
	handle    *C.LoKit
	passwords *C.PasswordState
}

// Document wraps a C LoKitDocument handle with a back-reference to the
// originating [Office] for error retrieval.
type Document struct {
	handle *C.LoKitDocument
	office *Office
}

// ErrPasswordRejected reports a load that failed after LibreOffice asked for
// the document password and rejected the one given.
var ErrPasswordRejected = errors.New("wrong document password")

// InitWithUserProfile loads LibreOffice with a custom user profile directory.
func InitWithUserProfile(installPath, profilePath string) (*Office, error) {
	cInstall := C.CString(installPath)
	defer C.free(unsafe.Pointer(cInstall))

	cProfile := C.CString(profilePath)
	defer C.free(unsafe.Pointer(cProfile))

	if msg := C.lok_bridge_disable_nss_http(cInstall); msg != nil {
		return nil, fmt.Errorf("disable NSS HTTP fetches: %s", C.GoString(msg))
	}

	handle := C.lok_bridge_init_2(cInstall, cProfile)
	if handle == nil {
		return nil, errors.New("lok_bridge_init_2 returned nil")
	}

	passwords := C.lok_bridge_enable_document_password(handle)
	if passwords == nil {
		return nil, errors.New("enabling document passwords failed")
	}

	return &Office{handle: handle, passwords: passwords}, nil
}

// Destroy releases the LibreOfficeKit instance.
func (o *Office) Destroy() {
	if o.handle == nil {
		return
	}

	C.lok_bridge_destroy(o.handle)
	o.handle = nil

	C.lok_bridge_free_password_state(o.passwords)
	o.passwords = nil
}

// lastError returns an error built from LibreOffice's last error message,
// falling back to a generic message when LibreOffice reports no detail.
func (o *Office) lastError() error {
	msg := o.GetError()
	if msg == "" {
		msg = "libreoffice reported no error detail"
	}

	return errors.New(msg)
}

// GetError retrieves and returns the last error message from LibreOffice.
func (o *Office) GetError() string {
	cErr := C.lok_bridge_get_error(o.handle)
	if cErr == nil {
		return ""
	}

	msg := C.GoString(cErr)
	C.lok_bridge_free_error(o.handle, cErr)

	return msg
}

// GetVersionInfo returns LibreOffice version information as a JSON string.
func (o *Office) GetVersionInfo() string {
	cInfo := C.lok_bridge_get_version_info(o.handle)
	if cInfo == nil {
		return ""
	}

	info := C.GoString(cInfo)
	C.lok_bridge_free_error(o.handle, cInfo)

	return info
}

// HasTrimMemory reports whether the loaded LibreOffice version supports
// the trimMemory API (available since LibreOffice 7.6).
func (o *Office) HasTrimMemory() bool {
	return C.lok_bridge_has_trim_memory(o.handle) != 0
}

// RunMacro runs a Basic macro by its macro:// URL.
// LOK runMacro returns 0 on failure, unlike typical C convention.
func (o *Office) RunMacro(url string) error {
	cURL := C.CString(url)
	defer C.free(unsafe.Pointer(cURL))

	if C.lok_bridge_run_macro(o.handle, cURL) == 0 {
		return o.lastError()
	}

	return nil
}

// TrimMemory asks LibreOffice to release cached memory. The target parameter
// controls aggressiveness: 0 for gentle, 2000 for aggressive.
func (o *Office) TrimMemory(target int) {
	C.lok_bridge_trim_memory(o.handle, C.int(target))
}

// LoadDocument opens a document at the given file path with the given load
// options. A non-empty password answers LibreOffice's password request for an
// encrypted document; otherwise, or when the password is wrong, loading an
// encrypted document fails.
func (o *Office) LoadDocument(path, options, password string) (*Document, error) {
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))

	cOptions := C.CString(options)
	defer C.free(unsafe.Pointer(cOptions))

	var cPassword *C.char
	if password != "" {
		cPassword = C.CString(password)
		defer C.free(unsafe.Pointer(cPassword))
	}

	handle := C.lok_bridge_document_load_with_password(o.handle, o.passwords, cPath, cOptions, cPassword)
	if handle == nil {
		if o.passwords.nRequests > 0 {
			return nil, fmt.Errorf("%w: %w", ErrPasswordRejected, o.lastError())
		}

		return nil, o.lastError()
	}

	return &Document{handle: handle, office: o}, nil
}

// Destroy releases the document handle.
func (d *Document) Destroy() {
	if d.handle == nil {
		return
	}

	C.lok_bridge_document_destroy(d.handle)
	d.handle = nil
}

// SaveAs exports the document to the given path in the specified format.
// LOK saveAs returns 0 on failure, unlike typical C convention.
func (d *Document) SaveAs(path, format, filterOptions string) error {
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))

	cFormat := C.CString(format)
	defer C.free(unsafe.Pointer(cFormat))

	cFilter := C.CString(filterOptions)
	defer C.free(unsafe.Pointer(cFilter))

	result := C.lok_bridge_document_save_as(d.handle, cPath, cFormat, cFilter)
	if result == 0 {
		return d.office.lastError()
	}

	return nil
}

// GetType returns the document type as an integer matching LOK's
// LibreOfficeKitDocumentType enum.
func (d *Document) GetType() int {
	return int(C.lok_bridge_document_get_type(d.handle))
}

// GetParts returns LOK's part count: pages for a text document, slides or
// pages for a presentation or drawing, sheets for a spreadsheet.
func (d *Document) GetParts() int {
	return int(C.lok_bridge_document_get_parts(d.handle))
}

// GetPartInfo returns LOK's JSON description of the 0-based part, such as
// {"visible": "0", ...} for a hidden slide, or "" when LibreOffice has none.
func (d *Document) GetPartInfo(part int) string {
	info := C.lok_bridge_document_get_part_info(d.handle, C.int(part))
	if info == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(info))

	return C.GoString(info)
}
