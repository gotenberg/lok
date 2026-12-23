//go:build integration

package integration

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"

	"github.com/gotenberg/lok/pkg/lok"
)

// convertFixture runs a full [lok.Convert] of input into a temp PDF and returns
// its path, failing the test if conversion or the %PDF check fails.
func convertFixture(t *testing.T, input string, opts lok.Options) string {
	t.Helper()

	out := filepath.Join(t.TempDir(), "out.pdf")

	if _, err := lok.Convert(sharedOffice, input, out, opts); err != nil {
		t.Fatalf("Convert failed: %v", err)
	}

	assertValidPDF(t, out)

	return out
}

func approxEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

// TestBehavior_PageRanges validates that PageRanges limits the exported pages.
// document.docx is five pages.
func TestBehavior_PageRanges(t *testing.T) {
	input := testdataPath(t, "document.docx")

	cases := []struct {
		ranges string
		want   int
	}{
		{"", 5},
		{"1", 1},
		{"1-3", 3},
		{"2-5", 4},
	}

	for _, c := range cases {
		opts := lok.DefaultOptions()
		opts.PageRanges = c.ranges

		out := convertFixture(t, input, opts)

		if got := pdfPageCount(t, out); got != c.want {
			t.Errorf("PageRanges=%q: got %d pages, want %d", c.ranges, got, c.want)
		}
	}
}

// TestBehavior_DefaultPageSize validates that a default conversion of
// document.docx yields its native US Letter portrait geometry (612x792 pts).
func TestBehavior_DefaultPageSize(t *testing.T) {
	input := testdataPath(t, "document.docx")

	out := convertFixture(t, input, lok.DefaultOptions())
	w, h := pdfPageSize(t, out)

	if !approxEqual(w, 612, 2) || !approxEqual(h, 792, 2) {
		t.Errorf("default page size = %.1f x %.1f pts, want ~612 x 792 (Letter portrait)", w, h)
	}

	if w >= h {
		t.Errorf("expected portrait (width < height), got %.1f x %.1f", w, h)
	}
}

// TestBehavior_PDFAConformance validates that PDFVersion produces a PDF that
// conforms to the corresponding PDF/A profile.
func TestBehavior_PDFAConformance(t *testing.T) {
	input := testdataPath(t, "document.docx")

	cases := []struct {
		version int
		profile models.PDFAProfile
	}{
		{1, models.PDFA1b},
		{2, models.PDFA2b},
		{3, models.PDFA3b},
	}

	for _, c := range cases {
		opts := lok.DefaultOptions()
		opts.PDFVersion = c.version

		out := convertFixture(t, input, opts)
		assertPDFACompliant(t, out, c.profile)
	}
}

// TestBehavior_DefaultIsNotPDFA confirms the validator discriminates: a default
// export (PDFVersion 0) is not PDF/A-2b conformant.
func TestBehavior_DefaultIsNotPDFA(t *testing.T) {
	input := testdataPath(t, "document.docx")

	out := convertFixture(t, input, lok.DefaultOptions())

	if len(pdfaViolations(t, out, models.PDFA2b)) == 0 {
		t.Error("expected default export to be non-PDF/A-2b")
	}
}

// TestBehavior_HasTrimMemory validates that the trimMemory API is available on
// the test image (LibreOffice from trixie-backports, built with -DLOK_HAS_TRIM_MEMORY).
func TestBehavior_HasTrimMemory(t *testing.T) {
	if !sharedOffice.HasTrimMemory() {
		t.Fatal("expected trimMemory support on the test image LibreOffice; check -DLOK_HAS_TRIM_MEMORY in the build")
	}
}

// TestBehavior_Landscape validates that landscape orientation rotates the page
// so width exceeds height. document.docx is US Letter, so landscape is 792x612.
func TestBehavior_Landscape(t *testing.T) {
	input := testdataPath(t, "document.docx")

	opts := lok.DefaultOptions()
	opts.Landscape = true
	w, h := pdfPageSize(t, convertFixture(t, input, opts))

	if w <= h {
		t.Fatalf("landscape: expected width > height, got %.0f x %.0f", w, h)
	}

	if !approxEqual(w, 792, 2) || !approxEqual(h, 612, 2) {
		t.Errorf("landscape page size = %.1f x %.1f, want ~792 x 612", w, h)
	}
}

// TestBehavior_PaperFormat validates that PaperFormat overrides the document's
// native size: an A4 request yields A4 (595x842 pts) instead of Letter.
func TestBehavior_PaperFormat(t *testing.T) {
	input := testdataPath(t, "document.docx")

	opts := lok.DefaultOptions()
	opts.PaperFormat = lok.PaperFormatA4
	w, h := pdfPageSize(t, convertFixture(t, input, opts))

	if !approxEqual(w, 595, 2) || !approxEqual(h, 842, 2) {
		t.Errorf("A4 page size = %.1f x %.1f, want ~595 x 842", w, h)
	}
}

// TestBehavior_PaperFormatLandscape validates a paper format combined with
// landscape orientation: A4 landscape is 842x595 pts.
func TestBehavior_PaperFormatLandscape(t *testing.T) {
	input := testdataPath(t, "document.docx")

	opts := lok.DefaultOptions()
	opts.PaperFormat = lok.PaperFormatA4
	opts.Landscape = true
	w, h := pdfPageSize(t, convertFixture(t, input, opts))

	if !approxEqual(w, 842, 2) || !approxEqual(h, 595, 2) {
		t.Errorf("A4 landscape size = %.1f x %.1f, want ~842 x 595", w, h)
	}
}

// TestBehavior_CustomPaperSize validates a custom (user) paper size in 1/100 mm:
// 100x200 mm is 283x567 pts.
func TestBehavior_CustomPaperSize(t *testing.T) {
	input := testdataPath(t, "document.docx")

	opts := lok.DefaultOptions()
	opts.PaperFormat = lok.PaperFormatUser
	opts.PaperWidth = 10000  // 100 mm
	opts.PaperHeight = 20000 // 200 mm
	w, h := pdfPageSize(t, convertFixture(t, input, opts))

	if !approxEqual(w, 283, 2) || !approxEqual(h, 567, 2) {
		t.Errorf("custom page size = %.1f x %.1f, want ~283 x 567", w, h)
	}
}

// TestBehavior_CalcLandscape validates that landscape orientation applies to
// spreadsheets as well, not only text documents.
func TestBehavior_CalcLandscape(t *testing.T) {
	input := testdataPath(t, "spreadsheet.xlsx")

	opts := lok.DefaultOptions()
	opts.Landscape = true
	w, h := pdfPageSize(t, convertFixture(t, input, opts))

	if w <= h {
		t.Fatalf("calc landscape: expected width > height, got %.0f x %.0f", w, h)
	}
}

// TestBehavior_SinglePageSheetsScrolled validates that a workbook saved scrolled
// away from the top-left cell still renders in full with SinglePageSheets. The
// fixture is saved scrolled to row 37; without the topLeftCell reset the page
// would start there and drop the header, so the "Meteor" column header only
// appears when the whole sheet is rendered. Text extraction can split a word of
// the LibreOffice 26.8 export ("Met eor"), so the match ignores spaces.
// See https://github.com/gotenberg/gotenberg/issues/1222.
func TestBehavior_SinglePageSheetsScrolled(t *testing.T) {
	input := testdataPath(t, "spreadsheet-scrolled.xlsx")

	opts := lok.DefaultOptions()
	opts.SinglePageSheets = true

	text := strings.ReplaceAll(pdfText(t, convertFixture(t, input, opts)), " ", "")
	if !strings.Contains(text, "Meteor") {
		t.Fatalf("SinglePageSheets dropped the header rows: %q not found in the rendered PDF", "Meteor")
	}
}

// TestBehavior_WorkingFilesBesideOutput validates that a conversion works
// without the system temporary directory, and leaves its PDF alone beside it.
// See https://github.com/gotenberg/gotenberg/issues/1784.
func TestBehavior_WorkingFilesBesideOutput(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))

	opts := lok.DefaultOptions()
	opts.SinglePageSheets = true

	outputDir := t.TempDir()
	_, err := lok.Convert(sharedOffice, testdataPath(t, "spreadsheet-scrolled.xlsx"), filepath.Join(outputDir, "output.pdf"), opts)
	if err != nil {
		t.Fatalf("Convert failed: %v", err)
	}

	entries, err := os.ReadDir(outputDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "output.pdf" {
		t.Fatalf("expected the PDF alone, got %v", entries)
	}
}

// TestBehavior_UpdateIndexes validates that the index-refresh path runs through
// the preparation macro and produces a valid PDF.
func TestBehavior_UpdateIndexes(t *testing.T) {
	input := testdataPath(t, "document.docx")

	opts := lok.DefaultOptions()
	opts.UpdateIndexes = true

	convertFixture(t, input, opts)
}

// TestBehavior_DocumentMacrosStayOff validates that a document's own macros
// never run by default, while the conversion, preparation macro included,
// still succeeds. The load event of macro-onload.odt runs a Basic macro that
// writes the file LOK_TEST_MACRO_MARKER names.
func TestBehavior_DocumentMacrosStayOff(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	t.Setenv("LOK_TEST_MACRO_MARKER", marker)

	convertFixture(t, testdataPath(t, "macro-onload.odt"), lok.DefaultOptions())

	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the document's load macro ran: stat %s: %v", marker, err)
	}
}

// TestBehavior_DocumentMacrosRunWhenEnabled is the control for
// [TestBehavior_DocumentMacrosStayOff]: with EnableMacros, the document's load
// macro writes the marker.
func TestBehavior_DocumentMacrosRunWhenEnabled(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	t.Setenv("LOK_TEST_MACRO_MARKER", marker)

	opts := lok.DefaultOptions()
	opts.EnableMacros = true

	convertFixture(t, testdataPath(t, "macro-onload.odt"), opts)

	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the document's load macro did not run: %v", err)
	}
}

// TestBehavior_OptionsApplyPerConversion validates that Options take effect on
// every conversion independently on a reused Office: geometry from one Convert
// does not leak into the next, and a repeated option keeps working.
func TestBehavior_OptionsApplyPerConversion(t *testing.T) {
	input := testdataPath(t, "document.docx")

	landscape := lok.DefaultOptions()
	landscape.Landscape = true

	steps := []struct {
		name     string
		opts     lok.Options
		wantWide bool
	}{
		{"portrait", lok.DefaultOptions(), false},
		{"landscape", landscape, true},
		{"portrait again", lok.DefaultOptions(), false},
		{"landscape again", landscape, true},
	}

	for _, s := range steps {
		w, h := pdfPageSize(t, convertFixture(t, input, s.opts))

		if wide := w > h; wide != s.wantWide {
			t.Errorf("%s: got %.0f x %.0f (wide=%v), want wide=%v", s.name, w, h, wide, s.wantWide)
		}
	}
}

// TestBehavior_Watermarks confirms the plain and tiled watermarks each reach
// the PDF, under their own option. LibreOffice writes the plain watermark as
// text and the tiled one as outlines, so the tiled one is asserted on the
// rendered page.
func TestBehavior_Watermarks(t *testing.T) {
	input := testdataPath(t, "document.docx")
	plainPDF := convertFixture(t, input, lok.DefaultOptions())

	t.Run("plain", func(t *testing.T) {
		opts := lok.DefaultOptions()
		opts.NativeWatermarkText = "PLAINMARK"

		if text := pdfText(t, convertFixture(t, input, opts)); !strings.Contains(text, "PLAINMARK") {
			t.Fatalf("watermark missing from the PDF text:\n%s", text)
		}
		if text := pdfText(t, plainPDF); strings.Contains(text, "PLAINMARK") {
			t.Fatalf("a default conversion carries the watermark:\n%s", text)
		}
	})

	t.Run("tiled", func(t *testing.T) {
		opts := lok.DefaultOptions()
		opts.NativeTiledWatermarkText = "TILEDMARK"

		if bytes.Equal(pdfRenderFirstPage(t, convertFixture(t, input, opts)), pdfRenderFirstPage(t, plainPDF)) {
			t.Fatal("the tiled watermark left the first page unchanged")
		}
	})
}

// TestBehavior_WatermarkRotation confirms an explicit rotation of 0 reaches
// LibreOffice: on the portrait document.docx, the default watermark runs
// vertically, along the longer side, and rotation 0 draws it horizontal. The
// watermark is the only text above 40 pt: the body text is 11 pt.
func TestBehavior_WatermarkRotation(t *testing.T) {
	input := testdataPath(t, "document.docx")

	cases := []struct {
		name     string
		rotation *int
		// horizontal is false when the text must run vertically.
		horizontal bool
	}{
		{"default", nil, false},
		{"rotation 0", new(0), true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			opts := lok.DefaultOptions()
			opts.NativeWatermarkText = "ROTATEMARK"
			opts.NativeWatermarkRotateAngle = c.rotation

			var watermark strings.Builder
			for _, e := range pdfTextElements(t, convertFixture(t, input, opts)) {
				if e.FontSize < 40 {
					continue
				}

				watermark.WriteString(e.Text)

				if c.horizontal && !approxEqual(math.Cos(e.Angle), 1, 0.01) {
					t.Errorf("watermark run %q is at %.1f degrees, want horizontal", e.Text, e.Angle*180/math.Pi)
				}
				if !c.horizontal && !approxEqual(math.Cos(e.Angle), 0, 0.01) {
					t.Errorf("watermark run %q is at %.1f degrees, want vertical", e.Text, e.Angle*180/math.Pi)
				}
			}

			if got := watermark.String(); got != "ROTATEMARK" {
				t.Fatalf("watermark text = %q, want %q", got, "ROTATEMARK")
			}
		})
	}
}

// TestBehavior_PageLayout pins how LibreOffice writes PageLayout 3: always
// /TwoColumnRight, since it resets FirstPageOnLeft. A change upstream fails
// here. LibreOffice writes the catalog uncompressed, so the bytes carry it.
func TestBehavior_PageLayout(t *testing.T) {
	input := testdataPath(t, "document.docx")

	opts := lok.DefaultOptions()
	opts.PageLayout = 3
	opts.FirstPageOnLeft = true

	data, err := os.ReadFile(convertFixture(t, input, opts))
	if err != nil {
		t.Fatalf("reading the PDF: %v", err)
	}

	if !bytes.Contains(data, []byte("/PageLayout/TwoColumnRight")) {
		t.Fatal("PageLayout 3 did not write /PageLayout/TwoColumnRight")
	}
}

// TestBehavior_TaggedPdf confirms TaggedPdf, and PDFUniversalAccess through it,
// write a tagged PDF, while a default export stays untagged.
func TestBehavior_TaggedPdf(t *testing.T) {
	input := testdataPath(t, "document.docx")

	if pdfTagged(t, convertFixture(t, input, lok.DefaultOptions())) {
		t.Fatal("default export is tagged")
	}

	tagged := lok.DefaultOptions()
	tagged.TaggedPdf = true

	ua := lok.DefaultOptions()
	ua.PDFUniversalAccess = true

	for name, opts := range map[string]lok.Options{"TaggedPdf": tagged, "PDFUniversalAccess": ua} {
		t.Run(name, func(t *testing.T) {
			if !pdfTagged(t, convertFixture(t, input, opts)) {
				t.Fatal("export is not tagged")
			}
		})
	}
}

// TestBehavior_DisplayPDFDocumentTitle pins that false removes
// /DisplayDocTitle true from the catalog. LibreOffice writes it for a titled
// document unless told otherwise, and always for PDF/UA. The catalog is
// uncompressed, so the bytes carry it.
func TestBehavior_DisplayPDFDocumentTitle(t *testing.T) {
	input := testdataPath(t, "titled.fodt")

	read := func(opts lok.Options) []byte {
		data, err := os.ReadFile(convertFixture(t, input, opts))
		if err != nil {
			t.Fatalf("reading the PDF: %v", err)
		}

		return data
	}

	if !bytes.Contains(read(lok.DefaultOptions()), []byte("/DisplayDocTitle true")) {
		t.Fatal("the default export writes no /DisplayDocTitle, so this test proves nothing")
	}

	opts := lok.DefaultOptions()
	opts.DisplayPDFDocumentTitle = false

	if bytes.Contains(read(opts), []byte("/DisplayDocTitle true")) {
		t.Fatal("DisplayPDFDocumentTitle=false still writes /DisplayDocTitle true")
	}
}

// TestBehavior_ExportNotes pins that a comment becomes a /Text annotation only
// with ExportNotes. LibreOffice's export filter exports comments unless told
// not to.
func TestBehavior_ExportNotes(t *testing.T) {
	input := testdataPath(t, "comment.fodt")

	hasText := func(opts lok.Options) bool {
		return slices.Contains(pdfAnnotationSubtypes(t, convertFixture(t, input, opts)), "Text")
	}

	if hasText(lok.DefaultOptions()) {
		t.Fatal("the default export has a /Text annotation")
	}

	opts := lok.DefaultOptions()
	opts.ExportNotes = true

	if !hasText(opts) {
		t.Fatal("ExportNotes=true has no /Text annotation")
	}
}

// TestBehavior_SkipEmptyPages pins that the blank page Writer inserts before a
// section that starts on a right page stays, unless SkipEmptyPages. LibreOffice's
// export filter skips it unless told not to.
func TestBehavior_SkipEmptyPages(t *testing.T) {
	input := testdataPath(t, "odd-page.fodt")

	if got := pdfPageCount(t, convertFixture(t, input, lok.DefaultOptions())); got != 3 {
		t.Fatalf("the default export has %d pages, want 3", got)
	}

	opts := lok.DefaultOptions()
	opts.SkipEmptyPages = true

	if got := pdfPageCount(t, convertFixture(t, input, opts)); got != 2 {
		t.Fatalf("SkipEmptyPages=true has %d pages, want 2", got)
	}
}

// TestConvert_PageCount pins the pages [lok.Report] says PageRanges numbers,
// from [lok.Convert] and [lok.CountPages] alike: LibreOfficeKit's part count
// once the page setup applies, but for a spreadsheet, whose parts are sheets,
// and a text document exported with SkipEmptyPages, whose numbering leaves
// the blank pages out.
func TestConvert_PageCount(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		mutate     func(*lok.Options)
		wantCount  int
		wantHidden []int
		// wantPDF is the page count of the PDF, when every numbered page
		// reaches it.
		wantPDF int
	}{
		{name: "text", input: "document.docx", wantCount: 5, wantPDF: 5},
		{name: "text with an inserted blank page", input: "odd-page.fodt", wantCount: 3, wantPDF: 3},
		{name: "text with SkipEmptyPages", input: "odd-page.fodt", mutate: func(o *lok.Options) { o.SkipEmptyPages = true }, wantCount: 0},
		{name: "presentation with hidden slides", input: "hidden-slides.fodp", wantCount: 4, wantHidden: []int{2, 4}},
		{name: "spreadsheet", input: "spreadsheet.xlsx", wantCount: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := lok.DefaultOptions()
			if tt.mutate != nil {
				tt.mutate(&opts)
			}

			input := testdataPath(t, tt.input)
			out := filepath.Join(t.TempDir(), "out.pdf")

			converted, err := lok.Convert(sharedOffice, input, out, opts)
			if err != nil {
				t.Fatalf("Convert failed: %v", err)
			}

			counted, err := lok.CountPages(sharedOffice, input, opts)
			if err != nil {
				t.Fatalf("CountPages failed: %v", err)
			}

			for name, report := range map[string]lok.Report{"Convert": converted, "CountPages": counted} {
				if report.PageCount != tt.wantCount || !slices.Equal(report.HiddenSlides, tt.wantHidden) {
					t.Errorf("%s: PageCount = %d, HiddenSlides = %v, want %d and %v", name, report.PageCount, report.HiddenSlides, tt.wantCount, tt.wantHidden)
				}
			}

			if tt.wantPDF > 0 {
				if got := pdfPageCount(t, out); got != tt.wantPDF {
					t.Errorf("the PDF has %d pages, want %d", got, tt.wantPDF)
				}
			}
		})
	}
}

// TestBehavior_HiddenSlidesOnly pins that a PageRanges selecting only hidden
// slides fails, which is why [lok.Report] lists them.
func TestBehavior_HiddenSlidesOnly(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.PageRanges = "2"

	_, err := lok.Convert(sharedOffice, testdataPath(t, "hidden-slides.fodp"), filepath.Join(t.TempDir(), "out.pdf"), opts)
	if !errors.Is(err, lok.ErrSaveFailed) {
		t.Fatalf("Convert err = %v, want %v", err, lok.ErrSaveFailed)
	}
}

// TestCountPages_FollowsPageSetup pins that [lok.CountPages] counts the pages
// once the page setup applies, as the export lays them out.
func TestCountPages_FollowsPageSetup(t *testing.T) {
	var body strings.Builder
	for i := range 300 {
		fmt.Fprintf(&body, "<text:p>Paragraph %d flows from page to page, so the page setup decides how many pages there are.</text:p>", i)
	}

	input := writeFixture(t, "flowing.fodt", `<?xml version="1.0" encoding="UTF-8"?>
<office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.text">
  <office:body><office:text>`+body.String()+`</office:text></office:body>
</office:document>`)

	counts := make(map[bool]int)
	for _, landscape := range []bool{false, true} {
		opts := lok.DefaultOptions()
		opts.Landscape = landscape

		report, err := lok.CountPages(sharedOffice, input, opts)
		if err != nil {
			t.Fatalf("CountPages failed: %v", err)
		}

		if got := pdfPageCount(t, convertFixture(t, input, opts)); report.PageCount != got {
			t.Errorf("landscape %v: PageCount = %d, the PDF has %d pages", landscape, report.PageCount, got)
		}

		counts[landscape] = report.PageCount
	}

	if counts[false] == counts[true] {
		t.Fatalf("portrait and landscape both count %d pages, so this test proves nothing", counts[false])
	}
}
