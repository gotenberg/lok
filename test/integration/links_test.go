//go:build integration

package integration

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"

	"github.com/gotenberg/lok/pkg/lok"
)

// linkedDocument writes a presentation, a drawing or a spreadsheet of five
// pages, P1 to P5, each with a link to every page and one to a file. P2 is
// hidden. P3 of the spreadsheet is empty, and P4 takes several ordinary pages.
func linkedDocument(t *testing.T, kind string) string {
	t.Helper()

	links := func(target string) []string {
		var links []string
		for n := range 5 {
			links = append(links, fmt.Sprintf(`<text:p><text:a xlink:href="#P%d%s">to %d</text:a></text:p>`, n+1, target, n+1))
		}

		return append(links, `<text:p><text:a xlink:href="file:///srv/report.docx">file</text:a></text:p>`)
	}

	var body strings.Builder
	for n := 1; n <= 5; n++ {
		style := "V"
		if n == 2 {
			style = "H"
		}

		if kind == "spreadsheet" {
			fmt.Fprintf(&body, `<table:table table:name="P%d" table:style-name="%s">`, n, style)

			switch {
			case n == 3:
				body.WriteString(`<table:table-row><table:table-cell/></table:table-row>`)
			default:
				for _, link := range append(links(".A1"), `<text:p>cell-`+fmt.Sprint(n)+`</text:p>`) {
					body.WriteString(`<table:table-row><table:table-cell office:value-type="string">` + link + `</table:table-cell></table:table-row>`)
				}
			}

			if n == 4 {
				body.WriteString(strings.Repeat(`<table:table-row><table:table-cell office:value-type="string"><text:p>row</text:p></table:table-cell></table:table-row>`, 200))
			}

			body.WriteString(`</table:table>`)

			continue
		}

		fmt.Fprintf(&body, `<draw:page draw:name="P%d" draw:master-page-name="D" draw:style-name="%s"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="15cm" svg:height="12cm"><draw:text-box><text:p>cell-%d</text:p>%s</draw:text-box></draw:frame></draw:page>`,
			n, style, n, strings.Join(links(""), ""))
	}

	return writeFixture(t, "linked document.f"+map[string]string{"presentation": "odp", "drawing": "odg", "spreadsheet": "ods"}[kind], `<?xml version="1.0" encoding="UTF-8"?>
<office:document `+odfNamespaces+` xmlns:xlink="http://www.w3.org/1999/xlink" office:mimetype="application/vnd.oasis.opendocument.`+map[string]string{"presentation": "presentation", "drawing": "graphics", "spreadsheet": "spreadsheet"}[kind]+`">
<office:automatic-styles>
<style:page-layout style:name="PL"><style:page-layout-properties fo:page-width="280mm" fo:page-height="157.5mm" style:print-orientation="landscape"/></style:page-layout>
<style:style style:name="V" style:family="table"><style:table-properties table:display="true"/></style:style>
<style:style style:name="H" style:family="table"><style:table-properties table:display="false"/></style:style>
<style:style style:name="V" style:family="drawing-page"><style:drawing-page-properties presentation:visibility="visible"/></style:style>
<style:style style:name="H" style:family="drawing-page"><style:drawing-page-properties presentation:visibility="hidden"/></style:style>
</office:automatic-styles>
<office:master-styles><style:master-page style:name="D" style:page-layout-name="PL"/></office:master-styles>
<office:body><office:`+kind+`>`+body.String()+`</office:`+kind+`></office:body>
</office:document>`)
}

// pageLinks returns, for each page with links, what it shows and where its links
// lead: "P4: 3 1 file".
func pageLinks(t *testing.T, path string) []string {
	t.Helper()

	r := openPDF(t, path)

	var pages []string
	for n := 1; n <= pdfPageCount(t, path); n++ {
		text, err := r.ExtractText(context.Background(), n)
		if err != nil {
			t.Fatalf("reading page %d of %q: %v", n, path, err)
		}

		annotations, err := r.ExtractAnnotations(context.Background(), n)
		if err != nil {
			t.Fatalf("reading the annotations of page %d of %q: %v", n, path, err)
		}

		if len(annotations) == 0 {
			continue
		}

		page := "P?:"
		if _, after, found := strings.Cut(text, "cell-"); found {
			page = "P" + after[:1] + ":"
		}

		for _, a := range annotations {
			switch {
			case a.DestPage > 0:
				page += fmt.Sprintf(" %d", a.DestPage)
			case a.URI == "file:///srv/report.docx":
				page += " file"
			default:
				page += fmt.Sprintf(" %q", a.URI)
			}
		}

		pages = append(pages, page)
	}

	return pages
}

// TestLinks_LeftOut pins where the links of an export that leaves pages out lead:
// to the page of their target, nowhere without one, and never to the document
// itself. A link to another file stays. LibreOffice does not tell the target of a
// link past the count of the pages, as one to P5 when only P2 is hidden: it
// leads nowhere too.
func TestLinks_LeftOut(t *testing.T) {
	single := func(o *lok.Options) { o.SinglePageSheets = true }

	tests := []struct {
		name, kind string
		options    []func(*lok.Options)
		want       []string
	}{
		{"range of slides", "presentation", []func(*lok.Options){func(o *lok.Options) { o.PageRanges = "3-4" }}, []string{"P3: 1 2 file", "P4: 1 2 file"}},
		{"range with a hidden slide", "presentation", []func(*lok.Options){func(o *lok.Options) { o.PageRanges = "2-3,5" }}, []string{"P3: 1 2 file", "P5: 1 2 file"}},
		{"range and hidden slides", "presentation", []func(*lok.Options){func(o *lok.Options) { o.PageRanges, o.ExportHiddenSlides = "2-3", true }}, []string{"P2: 1 2 file", "P3: 1 2 file"}},
		{"range in another order", "presentation", []func(*lok.Options){func(o *lok.Options) { o.PageRanges = "5,1" }}, []string{"P5: 2 1 file", "P1: 2 1 file"}},
		{"hidden slide", "presentation", nil, []string{"P1: 1 2 3 file", "P3: 1 2 3 file", "P4: 1 2 3 file", "P5: 1 2 3 file"}},
		{"range of a drawing", "drawing", []func(*lok.Options){func(o *lok.Options) { o.PageRanges = "4-" }}, []string{"P4: 1 2 file", "P5: 1 2 file"}},
		{"hidden sheet, single pages", "spreadsheet", []func(*lok.Options){single}, []string{"P1: 1 2 3 file", "P4: 1 2 3 file", "P5: 1 2 3 file"}},
		{"every sheet, single pages", "spreadsheet", []func(*lok.Options){single, func(o *lok.Options) { o.ExportHiddenSheets = true }}, []string{"P1: 1 2 3 4 file", "P2: 1 2 3 4 file", "P4: 1 2 3 4 file", "P5: 1 2 3 4 file"}},
		{"sheets, single pages", "spreadsheet", []func(*lok.Options){single, func(o *lok.Options) { o.SheetNumbers = []int{2, 5} }}, []string{"P2: 1 2 file", "P5: 1 2 file"}},
		{"range of single pages", "spreadsheet", []func(*lok.Options){single, func(o *lok.Options) { o.PageRanges = "2-" }}, []string{"P4: 1 2 file", "P5: 1 2 file"}},
		{"range of the sheets, single pages", "spreadsheet", []func(*lok.Options){single, func(o *lok.Options) { o.SheetNumbers, o.PageRanges = []int{1, 2, 5}, "3,2" }}, []string{"P5: 2 1 file", "P2: 2 1 file"}},
		{"sheets", "spreadsheet", []func(*lok.Options){func(o *lok.Options) { o.Sheets = []string{"P1", "P2"} }}, []string{"P1: 1 2 file", "P2: 1 2 file"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := lok.DefaultOptions()
			opts.PDFVersion = 2
			opts.TaggedPdf = true

			for _, option := range tt.options {
				option(&opts)
			}

			input := linkedDocument(t, tt.kind)
			out := convertFixture(t, input, opts)
			assertPDFACompliant(t, out, models.PDFA2b)

			if got := pageLinks(t, out); !slices.Equal(got, tt.want) {
				t.Errorf("links %q, want %q", got, tt.want)
			}

			content, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}

			if bytes.Contains(content, []byte(filepath.Dir(input))) {
				t.Error("the PDF holds the path of the document")
			}

			outline, err := openPDF(t, out).Bookmarks(context.Background())
			if err != nil {
				t.Fatalf("reading the bookmarks: %v", err)
			}

			// A page without a bookmark of its own, or out of its place, shows here.
			for i, b := range outline {
				if b.PageNumber != i+1 || !strings.HasPrefix(tt.want[i], b.Title+":") {
					t.Errorf("bookmark %d is %q on page %d, want the one of %q", i+1, b.Title, b.PageNumber, tt.want[i])
				}
			}

			if len(outline) != len(tt.want) {
				t.Errorf("%d bookmarks, want %d", len(outline), len(tt.want))
			}
		})
	}
}

// fileLinksDocument writes a document with the same links to files and to a place
// that does not exist.
func fileLinksDocument(t *testing.T, ext string) string {
	t.Helper()

	links := []string{
		"other.docx", "sub/page.html#part", "../up.docx", "../../../../../../../../../far.docx",
		"file:///srv/report.docx", "file:///tmp/report.docx", "https://example.com/", "#Missing",
	}

	if ext == "html" {
		return writeFixture(t, "links.html", `<!DOCTYPE html><html><body><p><a href="`+strings.Join(links, `">link</a></p><p><a href="`)+`">link</a></p></body></html>`)
	}

	text := `<text:p><text:a xlink:href="` + strings.Join(links, `">link</text:a></text:p><text:p><text:a xlink:href="`) + `">link</text:a></text:p>`
	kinds := map[string][3]string{
		"fodt": {"text", "text", text},
		"fods": {"spreadsheet", "spreadsheet", `<table:table table:name="One"><table:table-row><table:table-cell office:value-type="string">` + text + `</table:table-cell></table:table-row></table:table>`},
		"fodp": {"presentation", "presentation", `<draw:page draw:name="One" draw:master-page-name="D"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="15cm" svg:height="12cm"><draw:text-box>` + text + `</draw:text-box></draw:frame></draw:page>`},
		"fodg": {"graphics", "drawing", `<draw:page draw:name="One" draw:master-page-name="D"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="15cm" svg:height="12cm"><draw:text-box>` + text + `</draw:text-box></draw:frame></draw:page>`},
	}
	kind := kinds[ext]

	return writeFixture(t, "links."+ext, `<?xml version="1.0" encoding="UTF-8"?>
<office:document `+odfNamespaces+` xmlns:xlink="http://www.w3.org/1999/xlink" office:mimetype="application/vnd.oasis.opendocument.`+kind[0]+`">
<office:master-styles><style:master-page style:name="D"/></office:master-styles>
<office:body><office:`+kind[1]+`>`+kind[2]+`</office:`+kind[1]+`></office:body>
</office:document>`)
}

// TestLinks_Files pins that a relative link stays relative, that an absolute one
// stays as it is unless relative links are asked for, and that a link to a place
// that does not exist goes.
func TestLinks_Files(t *testing.T) {
	for _, ext := range []string{"fodt", "fods", "fodp", "fodg", "html"} {
		for _, relative := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, relative links %t", ext, relative), func(t *testing.T) {
				opts := lok.DefaultOptions()
				opts.PDFVersion = 2
				opts.TaggedPdf = true
				opts.ExportLinksRelativeFsys = relative

				input := fileLinksDocument(t, ext)
				out := convertFixture(t, input, opts)
				assertPDFACompliant(t, out, models.PDFA2b)

				folders := strings.Count(filepath.Dir(input), "/")
				root := strings.Repeat("../", folders)
				want := []string{"other.docx", "sub/page.html#part", "../up.docx", root + "far.docx", "file:///srv/report.docx", "file:///tmp/report.docx", "https://example.com/"}

				if relative {
					want[4], want[5] = root+"srv/report.docx", strings.Repeat("../", folders-1)+"report.docx"
				}

				annotations, err := openPDF(t, out).ExtractAnnotations(context.Background(), 1)
				if err != nil {
					t.Fatalf("reading the annotations: %v", err)
				}

				got := make([]string, 0, len(annotations))
				for _, a := range annotations {
					got = append(got, a.URI)
				}

				slices.Sort(got)
				slices.Sort(want)

				if !slices.Equal(got, want) {
					t.Errorf("links %q, want %q", got, want)
				}
			})
		}
	}
}

// TestLinks_SheetPosition pins that a link leads to its cell on the single page of
// a sheet, however long or wide the sheet is.
func TestLinks_SheetPosition(t *testing.T) {
	filled := func(count int) string {
		return strings.Repeat(`<table:table-row><table:table-cell office:value-type="string"><text:p>row</text:p></table:table-cell></table:table-row>`, count)
	}

	// A number stays in its cell, where a text would run past the last column.
	wide := `<table:table-row><table:table-cell office:value-type="string"><text:p>row</text:p></table:table-cell><table:table-cell table:number-columns-repeated="16382"/><table:table-cell office:value-type="float" office:value="1"><text:p>1</text:p></table:table-cell></table:table-row>`

	tests := []struct {
		name, target, rows string

		// after holds the rows of a sheet after the one of the target.
		after string

		// column and row count the columns and the rows before the target.
		column, row int
		only64Bit   bool
	}{
		{name: "short", target: "A300", rows: filled(300), row: 299},
		{name: "page breaks", target: "A300", rows: `<table:table-column/><table:table-column table:style-name="column"/>` + filled(100) + strings.Replace(filled(200), "<table:table-row>", `<table:table-row table:style-name="row">`, 1), row: 299},
		// The last sheet counts in larger units than points.
		{name: "short before a long one", target: "A300", rows: filled(300), after: filled(2000), row: 299},
		// Two million points: LibreOffice needs a page scale to place it.
		{name: "long", target: "A200000", rows: filled(1) + `<table:table-row table:number-rows-repeated="199998"><table:table-cell/></table:table-row>` + filled(1), row: 199999},
		{name: "every row", target: "A1048576", rows: filled(1) + `<table:table-row table:number-rows-repeated="1048574"><table:table-cell/></table:table-row>` + filled(1), row: 1048575, only64Bit: true},
		{name: "every column", target: "XFD1", rows: wide, column: 16383},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.only64Bit && strconv.IntSize == 32 {
				t.Skip("a 32-bit LibreOffice has no page that long")
			}

			opts := lok.DefaultOptions()
			opts.SinglePageSheets = true

			out := convertFixture(t, writeFixture(t, "rows.fods", `<?xml version="1.0" encoding="UTF-8"?>
<office:document `+odfNamespaces+` xmlns:xlink="http://www.w3.org/1999/xlink" office:mimetype="application/vnd.oasis.opendocument.spreadsheet">
<office:automatic-styles>
<style:style style:name="row" style:family="table-row"><style:table-row-properties fo:break-before="page"/></style:style>
<style:style style:name="column" style:family="table-column"><style:table-column-properties fo:break-before="page"/></style:style>
</office:automatic-styles>
<office:body><office:spreadsheet>
<table:table table:name="Index"><table:table-row><table:table-cell office:value-type="string"><text:p><text:a xlink:href="#Rows.`+tt.target+`">target</text:a></text:p></table:table-cell></table:table-row></table:table>
<table:table table:name="Rows">`+tt.rows+`</table:table>
<table:table table:name="After"><table:table-row><table:table-cell/></table:table-row>`+tt.after+`</table:table>
</office:spreadsheet></office:body>
</office:document>`), opts)

			content, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}

			_, link, _ := bytes.Cut(content, []byte("/Subtype/Link"))

			var page, generation int
			var x, y float64

			_, destination, _ := bytes.Cut(link, []byte("/Dest["))
			if _, err := fmt.Sscanf(string(destination), "%d %d R/XYZ %f %f", &page, &generation, &x, &y); err != nil {
				t.Fatalf("reading the destination of %.200q: %v", link, err)
			}

			var left, bottom, width, height float64

			_, object, _ := bytes.Cut(content, fmt.Appendf(nil, "\n%d 0 obj", page))
			_, box, _ := bytes.Cut(object, []byte("/MediaBox["))
			if _, err := fmt.Sscanf(string(box), "%f %f %f %f", &left, &bottom, &width, &height); err != nil {
				t.Fatalf("reading the size of page %d: %v", page, err)
			}

			// The rows and the columns of a sheet have the same size, which
			// LibreOffice rounds.
			wantX := width * float64(tt.column) / float64(tt.column+1)
			wantY := height / float64(tt.row+1)

			if math.Abs(x-wantX) > width/500 || math.Abs(y-wantY) > max(1, height/500) {
				t.Errorf("the link leads to %.1f, %.1f of a page of %.1f x %.1f, want %.1f, %.1f", x, y, width, height, wantX, wantY)
			}
		})
	}
}

// TestPageRanges_SheetPages pins the pages a range numbers with single pages, and
// that it fails as on ordinary pages when it selects none.
func TestPageRanges_SheetPages(t *testing.T) {
	input := workbook(t, "")

	tests := []struct {
		ranges string
		sheets []int
		want   []string // nil for a failure
	}{
		{"1", nil, []string{"cell-one"}},
		{"2-9", nil, []string{"1042", "cell-last"}},
		{"3,1", nil, []string{"cell-last", "cell-one"}},
		{"2", []int{1, 2, 3, 6}, []string{"cell-secret"}},
		{"4", nil, nil},
		{"0", nil, nil},
		{"4", []int{1, 2, 3, 6}, nil},
		{"1,1", nil, nil},
		{"1,x", nil, nil},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s of %v", tt.ranges, tt.sheets), func(t *testing.T) {
			opts := lok.DefaultOptions()
			opts.SinglePageSheets = true
			opts.PageRanges = tt.ranges
			opts.SheetNumbers = tt.sheets

			if tt.want == nil {
				_, err := lok.Convert(sharedOffice, input, filepath.Join(t.TempDir(), "out.pdf"), opts)
				if !errors.Is(err, lok.ErrSaveFailed) {
					t.Errorf("Convert err = %v, want %v", err, lok.ErrSaveFailed)
				}

				return
			}

			out := convertFixture(t, input, opts)
			if got := sheetCells(t, out); !slices.Equal(got, tt.want) || pdfPageCount(t, out) != len(tt.want) {
				t.Errorf("cells %v on %d pages, want %v", got, pdfPageCount(t, out), tt.want)
			}
		})
	}
}

// embeddedDocument writes the only file embedded in a PDF to a file with this
// name, and returns its path.
func embeddedDocument(t *testing.T, path, name string) string {
	t.Helper()

	files, err := openPDF(t, path).EmbeddedFiles(context.Background())
	if err != nil || len(files) != 1 {
		t.Fatalf("%d embedded files, %v, want 1", len(files), err)
	}

	embedded, err := files[0].Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = embedded.Close() }()

	body, err := io.ReadAll(embedded)
	if err != nil {
		t.Fatal(err)
	}

	return writeFixture(t, name, string(body))
}

// TestAddOriginalDocument_LeftOut pins that the document embedded in the PDF
// keeps what the pages leave out.
func TestAddOriginalDocument_LeftOut(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.AddOriginalDocumentAsStream = true
	opts.PageRanges = "3"

	input := embeddedDocument(t, convertFixture(t, linkedDocument(t, "presentation"), opts), "original.odp")

	text := pdfText(t, convertFixture(t, input, lok.DefaultOptions()))
	for _, want := range []string{"cell-1", "cell-3", "cell-5"} {
		if !strings.Contains(text, want) {
			t.Errorf("the embedded document has no %s", want)
		}
	}
}
