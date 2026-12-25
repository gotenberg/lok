//go:build integration

package integration

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"

	"github.com/gotenberg/lok/pkg/lok"
)

// points converts a length in 1/100 mm, the unit of the options, to points, the
// unit of a PDF.
func points(length int) float64 {
	return float64(length) * 72 / 2540
}

// pageLayout renders an ODF page layout of an A4 page with margins, in
// 1/100 mm. extra holds the header and footer styles, attributes the other
// page properties.
func pageLayout(name string, landscape bool, top, right, bottom, left int, attributes, extra string) string {
	width, height, orientation := 21000, 29700, "portrait"
	if landscape {
		width, height, orientation = height, width, "landscape"
	}

	return fmt.Sprintf(`<style:page-layout style:name="%s"><style:page-layout-properties fo:page-width="%.2fmm" fo:page-height="%.2fmm" style:print-orientation="%s" fo:margin-top="%.2fmm" fo:margin-right="%.2fmm" fo:margin-bottom="%.2fmm" fo:margin-left="%.2fmm" %s/>%s</style:page-layout>`,
		name, float64(width)/100, float64(height)/100, orientation,
		float64(top)/100, float64(right)/100, float64(bottom)/100, float64(left)/100, attributes, extra)
}

// headerHeight is the header style of a header whose text sits directly above
// the content when its margin does not stretch it.
const headerHeight = `<style:header-style><style:header-footer-properties fo:min-height="0mm" fo:margin-bottom="0mm"/></style:header-style>`

// textDocument writes a flat ODT. layouts and masters describe its pages, body
// its paragraphs.
func textDocument(t *testing.T, layouts, masters, styles, body string) string {
	t.Helper()

	return writeFixture(t, "pages.fodt", `<?xml version="1.0" encoding="UTF-8"?>
<office:document `+odfNamespaces+` office:mimetype="application/vnd.oasis.opendocument.text">
<office:automatic-styles>`+styles+layouts+`</office:automatic-styles>
<office:master-styles>`+masters+`</office:master-styles>
<office:body><office:text>`+body+`</office:text></office:body>
</office:document>`)
}

func paragraphs(count int) string {
	var b strings.Builder
	for i := range count {
		fmt.Fprintf(&b, "<text:p>P%d</text:p>", i)
	}

	return b.String()
}

// plainText writes a flat ODT of several pages on a single page style with these
// margins, in 1/100 mm.
func plainText(t *testing.T, top, right, bottom, left int) string {
	t.Helper()

	return textDocument(t, pageLayout("L", false, top, right, bottom, left, "", ""),
		`<style:master-page style:name="Standard" style:page-layout-name="L"/>`, "", paragraphs(130))
}

// headedText writes a flat ODT with a header of some lines, 10 mm from the
// edge.
func headedText(t *testing.T, lines int) string {
	t.Helper()

	return textDocument(t, pageLayout("L", false, 1000, 2000, 2000, 2000, "", headerHeight),
		`<style:master-page style:name="Standard" style:page-layout-name="L"><style:header>`+strings.Repeat(`<text:p>HEAD</text:p>`, lines)+`</style:header></style:master-page>`,
		"", paragraphs(60))
}

// sheet is a sheet of [spreadsheet], printed with the page style of its name.
type sheet struct {
	name          string
	columns, rows int
	layout        string
	header        string
	hidden        bool

	// attributes are those of its table.
	attributes string
}

// spreadsheet writes a flat ODS. Each cell is 40 x 10 mm.
func spreadsheet(t *testing.T, sheets ...sheet) string {
	t.Helper()

	var layouts, masters, tables strings.Builder
	for _, s := range sheets {
		layouts.WriteString(s.layout)
		masters.WriteString(`<style:master-page style:name="` + s.name + `" style:page-layout-name="` + s.name + `">` + s.header + `</style:master-page>`)
		layouts.WriteString(`<style:style style:name="T` + s.name + `" style:family="table" style:master-page-name="` + s.name + `"><style:table-properties table:display="` + strconv.FormatBool(!s.hidden) + `"/></style:style>`)

		fmt.Fprintf(&tables, `<table:table table:name="%s" table:style-name="T%s" %s><table:table-column table:style-name="C" table:number-columns-repeated="%d"/>`, s.name, s.name, s.attributes, s.columns)
		for row := range s.rows {
			tables.WriteString(`<table:table-row table:style-name="R">`)
			for column := range s.columns {
				fmt.Fprintf(&tables, `<table:table-cell office:value-type="string"><text:p>%s%dx%d</text:p></table:table-cell>`, s.name, row, column)
			}
			tables.WriteString(`</table:table-row>`)
		}
		tables.WriteString(`</table:table>`)
	}

	return writeFixture(t, "sheets.fods", `<?xml version="1.0" encoding="UTF-8"?>
<office:document `+odfNamespaces+` office:mimetype="application/vnd.oasis.opendocument.spreadsheet">
<office:automatic-styles>
<style:style style:name="C" style:family="table-column"><style:table-column-properties style:column-width="40mm"/></style:style>
<style:style style:name="R" style:family="table-row"><style:table-row-properties style:row-height="10mm" style:use-optimal-row-height="false"/></style:style>
`+layouts.String()+`</office:automatic-styles>
<office:master-styles>`+masters.String()+`</office:master-styles>
<office:body><office:spreadsheet>`+tables.String()+`</office:spreadsheet></office:body>
</office:document>`)
}

// wordDocument writes a DOCX with margins of 20 mm and one section.
func wordDocument(t *testing.T) string {
	t.Helper()

	var body strings.Builder
	for i := range 130 {
		fmt.Fprintf(&body, `<w:p><w:r><w:t>P%d</w:t></w:r></w:p>`, i)
	}

	path := filepath.Join(t.TempDir(), "word.docx")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	z := zip.NewWriter(f)
	for _, part := range []struct{ name, content string }{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body.String() + `<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1134" w:right="1134" w:bottom="1134" w:left="1134" w:header="567" w:footer="567" w:gutter="0"/></w:sectPr></w:body></w:document>`},
	} {
		w, err := z.Create(part.name)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := w.Write([]byte(part.content)); err != nil {
			t.Fatal(err)
		}
	}

	if err := z.Close(); err != nil {
		t.Fatal(err)
	}

	return path
}

// csvDocument writes a CSV of eight columns and 130 rows.
func csvDocument(t *testing.T) string {
	t.Helper()

	var rows strings.Builder
	for row := range 130 {
		for column := range 8 {
			fmt.Fprintf(&rows, "P%dx%d,", row, column)
		}
		rows.WriteString("\n")
	}

	return writeFixture(t, "rows.csv", rows.String())
}

// pageText returns the text runs of a page.
func pageText(t *testing.T, path string, page int) []models.TextElement {
	t.Helper()

	elements, err := openPDF(t, path).ExtractTextElements(context.Background(), page)
	if err != nil {
		t.Fatalf("extracting the text runs of page %d of %q: %v", page, path, err)
	}

	return elements
}

// origin returns the position of the top left run that starts with a prefix:
// its distance from the left and from the top edge of the page.
func origin(t *testing.T, path string, page int, prefix string) (float64, float64) {
	t.Helper()

	p, err := openPDF(t, path).Page(context.Background(), page)
	if err != nil {
		t.Fatalf("reading page %d of %q: %v", page, path, err)
	}

	left, top := p.Width, p.Height
	found := false
	for _, element := range pageText(t, path, page) {
		if strings.HasPrefix(element.Text, prefix) {
			left, top, found = min(left, element.X), min(top, p.Height-element.Y), true
		}
	}

	if !found {
		t.Fatalf("page %d of %q has no text starting with %q", page, path, prefix)
	}

	return left, top
}

// tolerance is what LibreOffice rounds a position by, in points.
const tolerance = 0.5

// TestPageSetup_Margins pins that the margins are the distance from the edges
// of every page to the content, for each kind of document that has margins: a
// change of a margin moves the text by as much, and a document converted with
// the margins looks like one written with them.
func TestPageSetup_Margins(t *testing.T) {
	tests := []struct {
		name  string
		input func(t *testing.T) string
	}{
		{"ODT", func(t *testing.T) string { return plainText(t, 2000, 2000, 2000, 2000) }},
		{"DOCX", wordDocument},
		{"CSV", csvDocument},
		{"ODS", func(t *testing.T) string {
			return spreadsheet(t, sheet{name: "P", columns: 6, rows: 60, layout: pageLayout("P", false, 2000, 2000, 2000, 2000, "", "")})
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := tt.input(t)

			convert := func(top, right, bottom, left int) string {
				opts := lok.DefaultOptions()
				// A CSV prints a header, which can push the content.
				opts.DisableCalcHeader = true
				opts.MarginTop, opts.MarginRight, opts.MarginBottom, opts.MarginLeft = new(top), new(right), new(bottom), new(left)

				return convertFixture(t, input, opts)
			}

			none := convert(0, 0, 0, 0)
			narrow := convert(1000, 1000, 1000, 1500)
			wide := convert(5000, 3000, 11000, 4000)

			for page := 1; page <= 2; page++ {
				left0, top0 := origin(t, none, page, "P")
				if left0 > 5 || top0 > 30 {
					t.Errorf("page %d without margins: the text starts at %.1f, %.1f, want the corner of the page", page, left0, top0)
				}

				left1, top1 := origin(t, narrow, page, "P")
				if !approxEqual(left1-left0, points(1500), tolerance) || !approxEqual(top1-top0, points(1000), tolerance) {
					t.Errorf("page %d: margins of 15 and 10 mm moved the text by %.1f, %.1f", page, left1-left0, top1-top0)
				}

				left2, top2 := origin(t, wide, page, "P")
				if !approxEqual(left2-left0, points(4000), tolerance) || !approxEqual(top2-top0, points(5000), tolerance) {
					t.Errorf("page %d: margins of 40 and 50 mm moved the text by %.1f, %.1f", page, left2-left0, top2-top0)
				}
			}

			for _, element := range pageText(t, wide, 1) {
				// The footer of a CSV prints in the margin.
				if strings.HasPrefix(element.Text, "P") && !strings.HasPrefix(element.Text, "Page") && element.Y < points(11000) {
					t.Errorf("%q is %.1f points from the bottom edge, inside a margin of %.1f", element.Text, element.Y, points(11000))
				}
			}

			if pdfPageCount(t, wide) <= pdfPageCount(t, none) {
				t.Errorf("%d pages with wide margins and %d without, want more", pdfPageCount(t, wide), pdfPageCount(t, none))
			}
		})
	}
}

// TestPageSetup_UnsetMarginKeepsTheDocument pins that a nil margin is not a
// zero one.
func TestPageSetup_UnsetMarginKeepsTheDocument(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.MarginTop = new(0)

	got := convertFixture(t, plainText(t, 3000, 2500, 3500, 4000), opts)
	want := convertFixture(t, plainText(t, 0, 2500, 3500, 4000), lok.DefaultOptions())

	assertSameText(t, got, want)
}

// assertSameText fails unless two PDFs have the same pages, with the same text
// at the same places.
func assertSameText(t *testing.T, got, want string) {
	t.Helper()

	if g, w := pdfPageCount(t, got), pdfPageCount(t, want); g != w {
		t.Fatalf("got %d pages, want %d", g, w)
	}

	for page := 1; page <= pdfPageCount(t, want); page++ {
		g, w := pageText(t, got, page), pageText(t, want, page)
		if len(g) != len(w) {
			t.Fatalf("page %d has %d text runs, want %d", page, len(g), len(w))
		}

		for i := range w {
			if g[i].Text != w[i].Text || !approxEqual(g[i].X, w[i].X, tolerance) || !approxEqual(g[i].Y, w[i].Y, tolerance) {
				t.Fatalf("page %d: got %q at %.1f, %.1f, want %q at %.1f, %.1f", page, g[i].Text, g[i].X, g[i].Y, w[i].Text, w[i].X, w[i].Y)
			}
		}
	}
}

// TestPageSetup_MarginsWithHeader pins that a header stays at its distance from
// the edge while the margin leaves it room, moves toward the edge otherwise,
// and pushes the content past that. It never overlaps the content.
func TestPageSetup_MarginsWithHeader(t *testing.T) {
	// A spreadsheet header of n lines, 10 mm from the edge.
	headedSheet := func(t *testing.T, lines int) string {
		return spreadsheet(t, sheet{
			name: "P", columns: 2, rows: 60,
			layout: pageLayout("P", false, 1000, 2000, 2000, 2000, "", headerHeight),
			header: `<style:header>` + strings.Repeat(`<text:p>HEAD</text:p>`, lines) + `</style:header>`,
		})
	}

	for name, input := range map[string]func(*testing.T, int) string{"ODT": headedText, "ODS": headedSheet} {
		t.Run(name, func(t *testing.T) {
			convert := func(lines, top int) string {
				opts := lok.DefaultOptions()
				opts.MarginTop = new(top)

				return convertFixture(t, input(t, lines), opts)
			}

			place := func(out string) (float64, float64) {
				_, head := origin(t, out, 1, "HEAD")
				_, body := origin(t, out, 1, "P")

				return head, body
			}

			_, untouched := origin(t, convertFixture(t, input(t, 1), lok.DefaultOptions()), 1, "HEAD")

			farHead, farBody := place(convert(1, 5000))
			if !approxEqual(farHead, untouched, tolerance) {
				t.Errorf("a margin with room moved the header from %.1f to %.1f", untouched, farHead)
			}

			nearHead, nearBody := place(convert(1, 1000))
			if nearHead >= untouched-1 {
				t.Errorf("the header stays at %.1f with a margin that leaves it no room", nearHead)
			}

			if !approxEqual(farBody-nearBody, points(4000), tolerance) {
				t.Errorf("40 mm of margin moved the text by %.1f, want %.1f", farBody-nearBody, points(4000))
			}

			// Eight lines are taller than 10 mm.
			tallHead, tallBody := place(convert(8, 1000))
			edgeHead, edgeBody := place(convert(8, 0))
			if !approxEqual(tallHead, edgeHead, tolerance) || !approxEqual(tallBody, edgeBody, tolerance) {
				t.Errorf("a tall header is at %.1f and its text at %.1f, want the edge like with no margin: %.1f and %.1f", tallHead, tallBody, edgeHead, edgeBody)
			}

			lowest := 0.0
			page, err := openPDF(t, convert(8, 1000)).Page(context.Background(), 1)
			if err != nil {
				t.Fatal(err)
			}

			heads := 0
			for _, element := range pageText(t, convert(8, 1000), 1) {
				if strings.HasPrefix(element.Text, "HEAD") {
					heads++
					lowest = max(lowest, page.Height-element.Y)
				}
			}

			if heads != 8 {
				t.Errorf("the page shows %d header lines, want 8", heads)
			}

			if tallBody-lowest < 8 {
				t.Errorf("the text at %.1f overlaps the header, whose last line is at %.1f", tallBody, lowest)
			}
		})
	}
}

// TestPageSetup_EveryPageStyle pins that the margins reach every page style a
// document prints with, on the orientation each has.
func TestPageSetup_EveryPageStyle(t *testing.T) {
	margins := func() lok.Options {
		opts := lok.DefaultOptions()
		opts.MarginTop, opts.MarginRight, opts.MarginBottom, opts.MarginLeft = new(3000), new(1000), new(1000), new(3000)

		return opts
	}

	text := func(usage string) string {
		first := pageLayout("L1", false, 2000, 1000, 1000, 2000, "", "")

		return textDocument(t,
			strings.Replace(first, `style:name="L1"`, `style:name="L1" style:page-usage="`+usage+`"`, 1)+pageLayout("L2", true, 1000, 2000, 2000, 1000, "", ""),
			`<style:master-page style:name="Standard" style:page-layout-name="L1"/><style:master-page style:name="Wide" style:page-layout-name="L2"/>`,
			`<style:style style:name="B" style:family="paragraph" style:master-page-name="Wide"/>`,
			paragraphs(60)+`<text:p text:style-name="B">P-landscape</text:p>`)
	}

	// The margins push the end of the first page to a second one, which only
	// then takes its own style.
	reflow := textDocument(t,
		pageLayout("L1", false, 0, 0, 0, 0, "", "")+pageLayout("L2", false, 6000, 1000, 1000, 6000, "", ""),
		`<style:master-page style:name="Follow" style:page-layout-name="L2"/><style:master-page style:name="Standard" style:page-layout-name="L1" style:next-style-name="Follow"/>`,
		"", paragraphs(58))

	tests := []struct {
		name  string
		input string
		pages int
	}{
		{"sections", text("all"), 3},
		{"mirrored margins", text("mirrored"), 3},
		{"style in use after a reflow", reflow, 2},
		{"sheets", spreadsheet(t,
			sheet{name: "Pa", columns: 2, rows: 2, layout: pageLayout("Pa", false, 2000, 1000, 1000, 2000, "", "")},
			sheet{name: "Pb", columns: 2, rows: 2, layout: pageLayout("Pb", true, 1000, 2000, 2000, 1000, "", "")},
		), 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := convertFixture(t, tt.input, margins())

			zero := lok.DefaultOptions()
			zero.MarginTop, zero.MarginRight, zero.MarginBottom, zero.MarginLeft = new(0), new(0), new(0), new(0)
			left0, top0 := origin(t, convertFixture(t, tt.input, zero), 1, "P")

			if got := pdfPageCount(t, out); got != tt.pages {
				t.Fatalf("got %d pages, want %d", got, tt.pages)
			}

			for page := 1; page <= tt.pages; page++ {
				// The left margin is the inner one, on the right of an even page.
				want := points(3000)
				if tt.name == "mirrored margins" && page == 2 {
					want = points(1000)
				}

				left, top := origin(t, out, page, "P")
				if !approxEqual(left-left0, want, tolerance) || !approxEqual(top-top0, points(3000), tolerance) {
					t.Errorf("page %d: the text is %.1f, %.1f from the corner, want %.1f, %.1f", page, left-left0, top-top0, want, points(3000))
				}
			}
		})
	}
}

// TestPageSetup_MarginsTooLarge pins the error of margins that leave no room,
// and that it does not stop the next conversion.
func TestPageSetup_MarginsTooLarge(t *testing.T) {
	inputs := map[string]string{
		"ODT": plainText(t, 2000, 2000, 2000, 2000),
		"CSV": csvDocument(t),
	}

	for name, input := range inputs {
		for side, mutate := range map[string]func(*lok.Options){
			"across":    func(o *lok.Options) { o.MarginLeft, o.MarginRight = new(10000), new(11000) },
			"down":      func(o *lok.Options) { o.MarginTop, o.MarginBottom = new(15000), new(15000) },
			"kept side": func(o *lok.Options) { o.MarginTop = new(28000) },
			// LibreOffice stores this one as 0.
			"wrapping":   func(o *lok.Options) { o.MarginTop = new(115600) },
			"very large": func(o *lok.Options) { o.MarginTop = new(math.MaxInt) },
		} {
			t.Run(name+" "+side, func(t *testing.T) {
				opts := lok.DefaultOptions()
				mutate(&opts)

				out := filepath.Join(t.TempDir(), "out.pdf")
				if _, err := lok.Convert(sharedOffice, input, out, opts); !errors.Is(err, lok.ErrMarginsTooLarge) {
					t.Fatalf("Convert err = %v, want %v", err, lok.ErrMarginsTooLarge)
				}

				if _, err := os.Stat(out); !os.IsNotExist(err) {
					t.Errorf("a failed conversion left an output: %v", err)
				}

				if _, err := lok.CountPages(sharedOffice, input, opts); !errors.Is(err, lok.ErrMarginsTooLarge) {
					t.Errorf("CountPages err = %v, want %v", err, lok.ErrMarginsTooLarge)
				}

				convertFixture(t, input, lok.DefaultOptions())
			})
		}
	}
}

// TestPageSetup_MarginsTooLargeOnSheets pins that margins need room on the pages
// that print, and on no other: not on those of a sheet that is hidden, left out,
// empty, or whose print range is set to none.
func TestPageSetup_MarginsTooLargeOnSheets(t *testing.T) {
	portrait := pageLayout("A", false, 1000, 1000, 1000, 1000, "", "")

	// Margins of 220 mm fit on the height of a portrait page only.
	landscape := func(rows int, hidden bool, attributes string) sheet {
		return sheet{name: "B", columns: 1, rows: rows, layout: pageLayout("B", true, 1000, 1000, 1000, 1000, "", ""), hidden: hidden, attributes: attributes}
	}

	// A header taller than the page.
	headed := sheet{
		name: "B", columns: 1, rows: 3, hidden: true,
		layout: pageLayout("B", false, 1000, 1000, 1000, 1000, "", headerHeight),
		header: `<style:header>` + strings.Repeat(`<text:p>HEAD</text:p>`, 100) + `</style:header>`,
	}

	tests := []struct {
		name    string
		sheet   sheet
		options func(*lok.Options)
		wantErr bool
	}{
		{name: "visible", sheet: landscape(3, false, ""), wantErr: true},
		{name: "visible and selected", sheet: landscape(3, false, ""), options: func(o *lok.Options) { o.Sheets = []string{"B"} }, wantErr: true},
		{name: "left out", sheet: landscape(3, false, ""), options: func(o *lok.Options) { o.Sheets = []string{"A", "C"} }},
		{name: "hidden", sheet: landscape(3, true, "")},
		{name: "hidden and exported", sheet: landscape(3, true, ""), options: func(o *lok.Options) { o.ExportHiddenSheets = true }, wantErr: true},
		{name: "hidden and selected", sheet: landscape(3, true, ""), options: func(o *lok.Options) { o.SheetNumbers = []int{2} }, wantErr: true},
		{name: "hidden with a header", sheet: headed},
		{name: "exported with a header", sheet: headed, options: func(o *lok.Options) { o.ExportHiddenSheets = true }, wantErr: true},
		{name: "empty", sheet: landscape(0, false, "")},
		{name: "no print range", sheet: landscape(3, false, `table:print="false"`)},
	}

	for _, tt := range tests {
		// Room is missing across as it is down.
		for _, turned := range []bool{false, true} {
			if turned && tt.sheet.header != "" {
				continue
			}

			t.Run(fmt.Sprintf("%s, turned %t", tt.name, turned), func(t *testing.T) {
				opts := lok.DefaultOptions()
				if tt.options != nil {
					tt.options(&opts)
				}

				first, second := sheet{name: "A", columns: 1, rows: 3, layout: portrait}, tt.sheet
				opts.MarginTop, opts.MarginBottom = new(11000), new(11000)

				if turned {
					first.layout = pageLayout("A", true, 1000, 1000, 1000, 1000, "", "")
					second.layout = pageLayout("B", false, 1000, 1000, 1000, 1000, "", "")
					opts.MarginTop, opts.MarginBottom = nil, nil
					opts.MarginLeft, opts.MarginRight = new(11000), new(11000)
				}

				input := spreadsheet(t, first, second)
				if !tt.wantErr {
					// LibreOffice tells of the next sheet for one without a page.
					last := first
					last.name, last.layout = "C", strings.ReplaceAll(first.layout, `"A"`, `"C"`)
					input = spreadsheet(t, first, second, last)
				}

				if tt.wantErr {
					_, err := lok.Convert(sharedOffice, input, filepath.Join(t.TempDir(), "out.pdf"), opts)
					if !errors.Is(err, lok.ErrMarginsTooLarge) {
						t.Fatalf("Convert err = %v, want %v", err, lok.ErrMarginsTooLarge)
					}

					return
				}

				if got := pageStarts(t, convertFixture(t, input, opts), "A0x0", "B0x0", "C0x0"); !slices.Equal(got, []string{"A0x0", "C0x0"}) {
					t.Errorf("the pages start with %q, want those of sheets A and C", got)
				}
			})
		}
	}

	t.Run("shared page style", func(t *testing.T) {
		b, err := os.ReadFile(spreadsheet(t, sheet{name: "A", columns: 2, rows: 3, layout: portrait}, landscape(3, true, "")))
		if err != nil {
			t.Fatal(err)
		}

		input := writeFixture(t, "shared.fods", strings.Replace(string(b), `style:master-page-name="A"`, `style:master-page-name="B"`, 1))

		opts := lok.DefaultOptions()
		opts.MarginTop, opts.MarginBottom = new(11000), new(11000)

		if _, err := lok.Convert(sharedOffice, input, filepath.Join(t.TempDir(), "out.pdf"), opts); !errors.Is(err, lok.ErrMarginsTooLarge) {
			t.Errorf("Convert err = %v, want %v", err, lok.ErrMarginsTooLarge)
		}
	})
}

// TestPageSetup_HiddenSheetOfTheEmbeddedDocument pins that a page without room
// keeps its size in the document that the PDF also holds.
func TestPageSetup_HiddenSheetOfTheEmbeddedDocument(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.AddOriginalDocumentAsStream = true
	opts.MarginTop, opts.MarginBottom = new(11000), new(11000)

	out := convertFixture(t, spreadsheet(t,
		sheet{name: "A", columns: 2, rows: 3, layout: pageLayout("A", false, 1000, 1000, 1000, 1000, "", "")},
		sheet{name: "B", columns: 2, rows: 3, layout: pageLayout("B", true, 1000, 1000, 1000, 1000, "", ""), hidden: true},
	), opts)

	opts = lok.DefaultOptions()
	opts.Sheets = []string{"B"}
	opts.MarginTop, opts.MarginBottom = new(1000), new(1000)

	width, height := pdfPageSize(t, convertFixture(t, embeddedDocument(t, out, "original.ods"), opts))
	if !approxEqual(width, points(29700), tolerance) || !approxEqual(height, points(21000), tolerance) {
		t.Errorf("the page of the hidden sheet is %.1fx%.1f, want A4 in landscape", width, height)
	}
}

// TestPageSetup_MarginsAfterPaper pins that the margins apply to the paper of
// the request, not to the document's.
func TestPageSetup_MarginsAfterPaper(t *testing.T) {
	input := plainText(t, 2000, 2000, 2000, 2000)

	opts := lok.DefaultOptions()
	opts.PaperFormat = lok.PaperFormatA5
	opts.MarginTop, opts.MarginBottom = new(12000), new(12000)

	if _, err := lok.Convert(sharedOffice, input, filepath.Join(t.TempDir(), "out.pdf"), opts); !errors.Is(err, lok.ErrMarginsTooLarge) {
		t.Errorf("A5 with 240 mm of margins: err = %v, want %v", err, lok.ErrMarginsTooLarge)
	}

	opts = lok.DefaultOptions()
	opts.Landscape = true
	opts.MarginLeft, opts.MarginRight = new(11000), new(11000)

	width, height := pdfPageSize(t, convertFixture(t, input, opts))
	if width <= height {
		t.Errorf("the page is %.1fx%.1f, want landscape", width, height)
	}
}

// TestPageSetup_CountPages pins that [lok.CountPages] numbers the pages the
// export makes with the margins, as a caller splits a document by them.
func TestPageSetup_CountPages(t *testing.T) {
	input := headedText(t, 8)

	opts := lok.DefaultOptions()
	opts.MarginTop, opts.MarginBottom = new(9000), new(9000)

	report, err := lok.CountPages(sharedOffice, input, opts)
	if err != nil {
		t.Fatalf("CountPages failed: %v", err)
	}

	whole := convertFixture(t, input, opts)
	if got := pdfPageCount(t, whole); report.PageCount != got {
		t.Fatalf("PageCount = %d, the PDF has %d pages", report.PageCount, got)
	}

	if plain := pdfPageCount(t, convertFixture(t, input, lok.DefaultOptions())); plain >= report.PageCount {
		t.Fatalf("the margins change nothing to the %d pages", plain)
	}

	opts.PageRanges = "2"
	_, wholeTop := origin(t, whole, 2, "P")
	_, partTop := origin(t, convertFixture(t, input, opts), 1, "P")

	if !approxEqual(wholeTop, partTop, tolerance) {
		t.Errorf("page 2 starts at %.1f alone and at %.1f in the whole document", partTop, wholeTop)
	}
}

// TestPageSetup_FitToPages pins the pages each sheet takes. The first sheet has
// twelve columns and sixty rows of 40 x 10 mm: 3 pages across and 3 down on A4
// with margins of 10 mm.
func TestPageSetup_FitToPages(t *testing.T) {
	large := func(attributes string) sheet {
		return sheet{name: "P", columns: 12, rows: 60, layout: pageLayout("P", false, 1000, 1000, 1000, 1000, attributes, "")}
	}
	small := sheet{name: "Q", columns: 2, rows: 2, layout: pageLayout("Q", true, 1000, 1000, 1000, 1000, "", "")}

	tests := []struct {
		name       string
		input      string
		wide, tall *int
		want       int
	}{
		{"unset", spreadsheet(t, large("")), nil, nil, 9},
		{"one page across", spreadsheet(t, large("")), new(1), nil, 1},
		{"one page down", spreadsheet(t, large("")), nil, new(1), 2},
		{"two pages across", spreadsheet(t, large("")), new(2), nil, 4},
		{"two pages down", spreadsheet(t, large("")), nil, new(2), 6},
		{"both", spreadsheet(t, large("")), new(1), new(1), 1},
		{"more than needed", spreadsheet(t, large("")), new(32767), new(32767), 9},
		{"each sheet", spreadsheet(t, large(""), small), new(1), new(1), 2},
		{"over the document's scale", spreadsheet(t, large(`style:scale-to="200%"`)), new(3), new(3), 9},
		{"over the document's fit", spreadsheet(t, large(`style:scale-to-X="1" style:scale-to-Y="1"`)), new(3), nil, 9},
		{"CSV", csvDocument(t), new(1), new(1), 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := lok.DefaultOptions()
			opts.FitToPagesWide, opts.FitToPagesTall = tt.wide, tt.tall

			if got := pdfPageCount(t, convertFixture(t, tt.input, opts)); got != tt.want {
				t.Errorf("got %d pages, want %d", got, tt.want)
			}
		})
	}

	t.Run("never enlarges", func(t *testing.T) {
		input := spreadsheet(t, small)

		opts := lok.DefaultOptions()
		opts.FitToPagesWide, opts.FitToPagesTall = new(1), new(1)

		assertSameText(t, convertFixture(t, input, opts), convertFixture(t, input, lok.DefaultOptions()))
	})

	t.Run("inside the margins", func(t *testing.T) {
		opts := lok.DefaultOptions()
		opts.FitToPagesWide, opts.FitToPagesTall = new(1), new(1)
		opts.MarginLeft, opts.MarginRight = new(5000), new(5000)

		out := convertFixture(t, spreadsheet(t, large("")), opts)
		if got := pdfPageCount(t, out); got != 1 {
			t.Fatalf("got %d pages, want 1", got)
		}

		for _, element := range pdfTextElements(t, out) {
			if element.X < points(5000) || element.X+element.Width > points(21000-5000) {
				t.Fatalf("%q at %.1f is inside a margin of %.1f", element.Text, element.X, points(5000))
			}
		}
	})
}

// TestPageSetup_SinglePageSheets pins that the margins go around a sheet printed
// on a single page, whatever the PDF version, and that such a page keeps every
// row: more than the 1,022 Calc prints on a page of a page style.
func TestPageSetup_SinglePageSheets(t *testing.T) {
	const rows = 1100

	var csv strings.Builder
	for i := range rows {
		fmt.Fprintf(&csv, "row%d,%d\n", i+1, i)
	}

	input := filepath.Join(t.TempDir(), "tall.csv")
	if err := os.WriteFile(input, []byte(csv.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	for version, profile := range []models.PDFAProfile{0: "", 1: models.PDFA1b, 2: models.PDFA2b, 3: models.PDFA3b, 4: models.PDFA4} {
		t.Run(fmt.Sprintf("version %d", version), func(t *testing.T) {
			opts := lok.DefaultOptions()
			opts.SinglePageSheets = true
			opts.PDFVersion = version

			width, height := pdfPageSize(t, convertFixture(t, input, opts))

			opts.MarginTop, opts.MarginRight, opts.MarginBottom, opts.MarginLeft = new(1000), new(500), new(0), new(2000)
			output := convertFixture(t, input, opts)

			gotWidth, gotHeight := pdfPageSize(t, output)
			if math.Abs(gotWidth-width-points(2500)) > 0.1 || math.Abs(gotHeight-height-points(1000)) > 0.1 {
				t.Errorf("a page of %.1f by %.1f with margins and %.1f by %.1f without", gotWidth, gotHeight, width, height)
			}

			if count := pdfPageCount(t, output); count != 1 {
				t.Errorf("%d pages, want 1", count)
			}

			last := fmt.Sprintf("row%d", rows)
			if text := pdfText(t, output); !strings.Contains(text, "row1") || !strings.Contains(text, last) {
				t.Errorf("the page has no %q", last)
			}

			if profile != "" {
				assertPDFACompliant(t, output, profile)
			}
		})
	}

	opts := lok.DefaultOptions()
	opts.SinglePageSheets = true
	opts.MarginLeft = new(508000)

	_, err := lok.Convert(sharedOffice, input, filepath.Join(t.TempDir(), "out.pdf"), opts)
	if !errors.Is(err, lok.ErrMarginsTooLarge) {
		t.Errorf("a margin as long as the longest page: %v, want ErrMarginsTooLarge", err)
	}
}

// TestPageSetup_Presentation pins that a presentation takes no margin and no
// fit, whatever they are.
func TestPageSetup_Presentation(t *testing.T) {
	input := testdataPath(t, "hidden-slides.fodp")

	opts := lok.DefaultOptions()
	opts.MarginTop, opts.MarginLeft = new(5000), new(90000)
	opts.FitToPagesWide = new(1)

	assertSameText(t, convertFixture(t, input, opts), convertFixture(t, input, lok.DefaultOptions()))
}

// TestPageSetup_Invalid pins that options out of range are refused before the
// document loads.
func TestPageSetup_Invalid(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.MarginTop = new(-1)

	_, err := lok.Convert(sharedOffice, "missing.docx", filepath.Join(t.TempDir(), "out.pdf"), opts)
	if !errors.Is(err, lok.ErrInvalidPageSetup) {
		t.Fatalf("Convert err = %v, want %v", err, lok.ErrInvalidPageSetup)
	}
}

// TestCLI_PageSetup pins the flags of a single-shot run, on a profile given by
// a relative path: LibreOffice reads and writes there too.
func TestCLI_PageSetup(t *testing.T) {
	dir := t.TempDir()
	input := spreadsheet(t, sheet{name: "P", columns: 12, rows: 60, layout: pageLayout("P", false, 1000, 1000, 1000, 1000, "", "")})

	run := func(args ...string) string {
		out := filepath.Join(dir, fmt.Sprintf("out%d.pdf", len(args)))
		cmd := exec.Command(cliBinary(t), append([]string{"--input-path", input, "--output-path", out, "--user-profile-path", "profile"}, args...)...)
		cmd.Dir = dir

		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("lok %v failed: %v: %s", args, err, output)
		}

		return out
	}

	left, _ := origin(t, run("--margin-left", "0"), 1, "P")
	if left > 5 {
		t.Errorf("--margin-left 0 leaves the text %.1f points from the edge", left)
	}

	if got := pdfPageCount(t, run("--fit-to-pages-wide", "1", "--fit-to-pages-tall", "1")); got != 1 {
		t.Errorf("--fit-to-pages-wide 1 --fit-to-pages-tall 1 gives %d pages, want 1", got)
	}

	leftovers, err := filepath.Glob(filepath.Join(dir, "profile", "lok-page-setup-*"))
	if err != nil || len(leftovers) > 0 {
		t.Errorf("the profile keeps %v (%v)", leftovers, err)
	}
}

// TestCLI_LongRunningPageSetup pins the codes a caller tells its own mistakes
// by, and that a request does not hand its page setup to the next one.
func TestCLI_LongRunningPageSetup(t *testing.T) {
	dir := t.TempDir()
	input := plainText(t, 2000, 2000, 2000, 2000)

	var requests strings.Builder
	for i, fields := range []string{
		``,
		`,"marginTop":20000,"marginBottom":20000`,
		`,"marginTop":-1`,
		`,"fitToPagesWide":0`,
		`,"fitToPagesTall":1,"singlePageSheets":true`,
		`,"marginTop":0`,
		``,
	} {
		fmt.Fprintf(&requests, `{"inputPath":%q,"outputPath":%q%s}`+"\n", input, filepath.Join(dir, fmt.Sprintf("%d.pdf", i)), fields)
	}

	cmd := exec.Command(cliBinary(t), "--long-running")
	cmd.Stdin = strings.NewReader(requests.String())

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("lok --long-running failed: %v: %s", err, out)
	}

	var codes []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		var resp longRunningResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("response %q is not JSON: %v", line, err)
		}

		codes = append(codes, resp.Code)
	}

	want := []string{"", "margins_too_large", "invalid_request", "invalid_request", "invalid_request", "", ""}
	if !slices.Equal(codes, want) {
		t.Fatalf("codes = %q, want %q", codes, want)
	}

	assertSameText(t, filepath.Join(dir, "6.pdf"), filepath.Join(dir, "0.pdf"))

	_, zero := origin(t, filepath.Join(dir, "5.pdf"), 1, "P")
	_, kept := origin(t, filepath.Join(dir, "0.pdf"), 1, "P")
	if !approxEqual(kept-zero, points(2000), tolerance) {
		t.Errorf("a margin of 0 moved the text by %.1f, want %.1f", kept-zero, points(2000))
	}
}
