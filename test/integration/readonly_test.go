//go:build integration

package integration

import (
	"context"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/gotenberg/litho/pkg/pdf"

	"github.com/gotenberg/lok/pkg/lok"
)

// darkTextPixels renders the text of the first page of the PDF at path, with
// no annotation drawn, and counts its dark pixels.
func darkTextPixels(t *testing.T, path string) int {
	t.Helper()

	img, err := openPDF(t, path).RenderPage(context.Background(), 1,
		pdf.WithRenderDPI(72), pdf.WithRenderContent(pdf.RenderText), pdf.WithRenderBackground(color.White))
	if err != nil {
		t.Fatalf("rendering the first page of %q: %v", path, err)
	}

	n := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if r, g, bl, _ := img.At(x, y).RGBA(); r+g+bl < 3*0x8000 {
				n++
			}
		}
	}

	return n
}

// TestConvert_ContentControlKeepsTheRowsBelow pins that a writable DOCX whose
// table holds a content control keeps the text of the rows below it when its
// form fields are exported. LibreOffice opens a writable file for editing,
// and then leaves the clip of the first row active after the form field;
// Convert loads the file read-only, unless run as root. See
// https://github.com/gotenberg/gotenberg/issues/1770.
func TestConvert_ContentControlKeepsTheRowsBelow(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("write permission does not bind root, which LibreOffice opens every file for editing as")
	}

	src, err := os.ReadFile(testdataPath(t, "content-control.docx"))
	if err != nil {
		t.Fatal(err)
	}

	input := filepath.Join(t.TempDir(), "content-control.docx")
	if err := os.WriteFile(input, src, 0o644); err != nil {
		t.Fatal(err)
	}

	// Gotenberg updates the indexes by default, and the refresh lays the
	// document out again: in an editable document, wrongly.
	withForms := lok.DefaultOptions()
	withForms.ExportFormFields = true
	withForms.UpdateIndexes = true
	withoutForms := withForms
	withoutForms.ExportFormFields = false

	// Without form fields, the content control's text is page text too:
	// "Before", "Sample" and "Visible label". With them, "Sample" is a
	// widget, which leaves more than half the text: "Visible label" alone
	// is twice "Sample". The bug leaves "Before" alone.
	on := darkTextPixels(t, convertFixture(t, input, withForms))
	off := darkTextPixels(t, convertFixture(t, input, withoutForms))

	if on*2 <= off {
		t.Errorf("text with form fields: %d dark pixels, without: %d; the rows below the content control are hidden", on, off)
	}

	info, err := os.Stat(input)
	if err != nil {
		t.Fatal(err)
	}

	if got := info.Mode().Perm(); got != 0o644 {
		t.Errorf("input mode after Convert = %o, want 644", got)
	}
}
