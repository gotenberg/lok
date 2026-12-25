//go:build integration

package integration

import (
	"archive/zip"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gotenberg/lok/pkg/lok"
)

// legacyCopy saves the fixture name in format, a binary format of
// Office 97-2003. LibreOffice writes it itself, so no binary fixture is needed.
func legacyCopy(t *testing.T, name, format string) string {
	t.Helper()

	doc, err := sharedOffice.LoadDocument(testdataPath(t, name))
	if err != nil {
		t.Fatalf("LoadDocument(%q) failed: %v", name, err)
	}
	defer doc.Close()

	path := filepath.Join(t.TempDir(), "legacy."+format)
	if err := doc.SaveAs(path, format, ""); err != nil {
		t.Fatalf("SaveAs %s failed: %v", format, err)
	}

	return path
}

// saveAsOffice converts input to opts.OutputFormat and returns the path of the
// result. It fails the test when the report is not empty.
func saveAsOffice(t *testing.T, input string, opts lok.Options) string {
	t.Helper()

	out := filepath.Join(t.TempDir(), "out."+opts.OutputFormat)

	report, err := lok.Convert(sharedOffice, input, out, opts)
	if err != nil {
		t.Fatalf("Convert to %s failed: %v", opts.OutputFormat, err)
	}

	if !reflect.DeepEqual(report, lok.Report{}) {
		t.Errorf("Convert to %s reports %+v, want an empty report", opts.OutputFormat, report)
	}

	return out
}

// packagePart returns the part name of the Office Open XML package at path.
func packagePart(t *testing.T, path, name string) string {
	t.Helper()

	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("opening %q as a package: %v", path, err)
	}
	defer r.Close()

	f, err := r.Open(name)
	if err != nil {
		t.Fatalf("opening the part %q: %v", name, err)
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("reading the part %q: %v", name, err)
	}

	return string(data)
}

func TestOutputFormat_UpgradesLegacyDocuments(t *testing.T) {
	for _, tc := range []struct {
		fixture, legacy, format, part, want string
	}{
		{"spreadsheet.xlsx", "xls", "xlsx", "xl/sharedStrings.xml", "Epsilon"},
		{"document.docx", "doc", "docx", "word/document.xml", "Lorem ipsum"},
		{"presentation.pptx", "ppt", "pptx", "ppt/presentation.xml", "sldId "},
	} {
		t.Run(tc.legacy+" to "+tc.format, func(t *testing.T) {
			opts := lok.DefaultOptions()
			opts.OutputFormat = tc.format

			out := saveAsOffice(t, legacyCopy(t, tc.fixture, tc.legacy), opts)

			if part := packagePart(t, out, tc.part); !strings.Contains(part, tc.want) {
				t.Errorf("%s lacks %q:\n%s", tc.part, tc.want, part)
			}
		})
	}
}

// TestOutputFormat_PDFIsTheDefault validates that "pdf" and an empty format
// both write a PDF.
func TestOutputFormat_PDFIsTheDefault(t *testing.T) {
	for _, format := range []string{"", "pdf"} {
		opts := lok.DefaultOptions()
		opts.OutputFormat = format

		convertFixture(t, testdataPath(t, "document.docx"), opts)
	}
}

// TestOutputFormat_KeepsTrackedChanges pins that a save keeps the tracked
// changes the PDF export accepts by default: accepting them would lose them.
func TestOutputFormat_KeepsTrackedChanges(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.OutputFormat = "docx"

	body := packagePart(t, saveAsOffice(t, trackedChangesDocument(t), opts), "word/document.xml")

	for _, want := range []string{"<w:ins ", "<w:del ", "INSERTEDTEXT", "DELETEDTEXT"} {
		if !strings.Contains(body, want) {
			t.Errorf("the saved document lacks %q:\n%s", want, body)
		}
	}
}

// TestOutputFormat_PDFOptionsDoNotApply pins that the options of the PDF
// export leave a saved workbook as it is: SinglePageSheets resets the scroll
// position of the sheets it prints, and no page is numbered 99.
func TestOutputFormat_PDFOptionsDoNotApply(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.OutputFormat = "xlsx"
	opts.SinglePageSheets = true
	opts.PageRanges = "99"

	sheet := packagePart(t, saveAsOffice(t, testdataPath(t, "spreadsheet-scrolled.xlsx"), opts), "xl/worksheets/sheet1.xml")

	if !strings.Contains(sheet, `topLeftCell="A37"`) {
		t.Error("the saved workbook lost its scroll position")
	}
}

// TestOutputFormat_PageGeometry pins that a save keeps the page setup unless
// asked to change it.
func TestOutputFormat_PageGeometry(t *testing.T) {
	for _, landscape := range []bool{false, true} {
		opts := lok.DefaultOptions()
		opts.OutputFormat = "docx"
		opts.Landscape = landscape

		body := packagePart(t, saveAsOffice(t, testdataPath(t, "document.docx"), opts), "word/document.xml")

		if got := strings.Contains(body, `w:orient="landscape"`); got != landscape {
			t.Errorf("Landscape %t: the saved document is in landscape: %t", landscape, got)
		}
	}
}

// TestOutputFormat_Password pins that an encrypted document saves decrypted,
// as it exports to PDF.
func TestOutputFormat_Password(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.OutputFormat = "docx"
	opts.Password = fixturePassword

	body := packagePart(t, saveAsOffice(t, encryptedCopy(t, "docx"), opts), "word/document.xml")

	if !strings.Contains(body, "Lorem ipsum") {
		t.Errorf("the saved document lacks its text:\n%s", body)
	}
}

// TestOutputFormat_DoesNotMatchTheDocument validates that LibreOffice refuses
// a format of another document type, rather than writing something else.
func TestOutputFormat_DoesNotMatchTheDocument(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.OutputFormat = "xlsx"

	_, err := lok.Convert(sharedOffice, testdataPath(t, "document.docx"), filepath.Join(t.TempDir(), "out.xlsx"), opts)
	if !errors.Is(err, lok.ErrSaveFailed) {
		t.Fatalf("Convert() = %v, want ErrSaveFailed", err)
	}
}

func TestOutputFormat_Invalid(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.OutputFormat = "html"

	_, err := lok.Convert(sharedOffice, testdataPath(t, "document.docx"), filepath.Join(t.TempDir(), "out.html"), opts)
	if !errors.Is(err, lok.ErrInvalidOutputFormat) {
		t.Fatalf("Convert() = %v, want ErrInvalidOutputFormat", err)
	}
}
