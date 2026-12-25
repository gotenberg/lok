package lok

import (
	"errors"
	"testing"
)

func TestInit_EmptyPath(t *testing.T) {
	_, err := Init("")
	if err == nil {
		t.Fatal("expected error for empty path")
	}

	if !errors.Is(err, ErrInitFailed) {
		t.Fatalf("expected ErrInitFailed, got: %v", err)
	}
}

func TestClose_Idempotent(t *testing.T) {
	o := &Office{closed: true}

	// Calling Close on an already-closed office must not panic.
	o.Close()
	o.Close()
}

func TestIsClosed(t *testing.T) {
	o := &Office{}

	if o.IsClosed() {
		t.Fatal("expected IsClosed to return false for new office")
	}

	o.closed = true

	if !o.IsClosed() {
		t.Fatal("expected IsClosed to return true after marking closed")
	}
}

func TestLoadDocument_AfterClose(t *testing.T) {
	o := &Office{closed: true}

	_, err := o.LoadDocument("test.docx")
	if err == nil {
		t.Fatal("expected error when loading document on closed office")
	}

	if !errors.Is(err, ErrOfficeDestroyed) {
		t.Fatalf("expected ErrOfficeDestroyed, got: %v", err)
	}
}

func TestHasTrimMemory_Closed(t *testing.T) {
	o := &Office{closed: true}

	if o.HasTrimMemory() {
		t.Fatal("a closed office must report no trim memory support")
	}
}

func TestDocumentURL(t *testing.T) {
	tests := map[string]string{
		"/srv/report.docx":        "file:///srv/report.docx",
		"/srv/50% #1?.docx":       "file:///srv/50%25%20%231%3F.docx",
		"/srv/a%20b.docx":         "file:///srv/a%2520b.docx",
		"/srv/http://b.docx":      "file:///srv/http:/b.docx",
		"file:///srv/a%20b.docx":  "file:///srv/a%20b.docx",
		"private:factory/swriter": "private:factory/swriter",
	}

	for path, want := range tests {
		if got := documentURL(path); got != want {
			t.Errorf("documentURL(%q) = %q, want %q", path, got, want)
		}
	}
}
