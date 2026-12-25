//go:build integration

package integration

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"

	"github.com/gotenberg/lok/pkg/lok"
)

// pageSizes returns the size of each page, rounded to a point.
func pageSizes(t *testing.T, path string) []string {
	t.Helper()

	r := openPDF(t, path)

	var sizes []string
	for n := 1; n <= pdfPageCount(t, path); n++ {
		page, err := r.Page(context.Background(), n)
		if err != nil {
			t.Fatalf("reading page %d of %q: %v", n, path, err)
		}

		sizes = append(sizes, fmt.Sprintf("%.0fx%.0f", page.Width, page.Height))
	}

	return sizes
}

// TestPaper_Orientation pins the orientation of the pages with a paper: each
// page's own, landscape, or the portrait of the paper. The landscape style of
// the last document comes into use only once the paper gets shorter.
func TestPaper_Orientation(t *testing.T) {
	layouts := pageLayout("L1", false, 1000, 1000, 1000, 1000, "", "") + pageLayout("L2", true, 1000, 1000, 1000, 1000, "", "")

	inputs := map[string]string{
		"text": textDocument(t, layouts,
			`<style:master-page style:name="Standard" style:page-layout-name="L1"/><style:master-page style:name="Wide" style:page-layout-name="L2"/>`,
			`<style:style style:name="B" style:family="paragraph" style:master-page-name="Wide"/>`,
			`<text:p>P</text:p><text:p text:style-name="B">P</text:p>`),
		"sheets": spreadsheet(t,
			sheet{name: "Pa", columns: 2, rows: 2, layout: pageLayout("Pa", false, 1000, 1000, 1000, 1000, "", "")},
			sheet{name: "Pb", columns: 2, rows: 2, layout: pageLayout("Pb", true, 1000, 1000, 1000, 1000, "", "")}),
		"style in use later": textDocument(t, layouts,
			`<style:master-page style:name="Wide" style:page-layout-name="L2"/><style:master-page style:name="Standard" style:page-layout-name="L1" style:next-style-name="Wide"/>`,
			"", paragraphs(50)),
	}

	tests := []struct {
		name            string
		keep, landscape bool
		want            []string
	}{
		{"own", true, false, []string{"420x595", "595x420"}},
		{"landscape", true, true, []string{"595x420", "595x420"}},
		{"as the paper", false, false, []string{"420x595", "420x595"}},
	}

	for name, input := range inputs {
		for _, tt := range tests {
			t.Run(name+"/"+tt.name, func(t *testing.T) {
				opts := lok.DefaultOptions()
				opts.PaperFormat = lok.PaperFormatA5
				opts.KeepPageOrientation, opts.Landscape = tt.keep, tt.landscape

				got := pageSizes(t, convertFixture(t, input, opts))
				if len(got) < 2 || !slices.Equal(got[:2], tt.want) {
					t.Errorf("pages %v, want %v first", got, tt.want)
				}
			})
		}
	}
}

// slides writes a presentation of two slides of 280 x 157.5 mm. The first has a
// link to the second at 20 mm from its left and top edges, a form field below,
// and a comment.
func slides(t *testing.T) string {
	t.Helper()

	return writeFixture(t, "slides.fodp", `<?xml version="1.0" encoding="UTF-8"?>
<office:document `+odfNamespaces+` xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:dc="http://purl.org/dc/elements/1.1/" office:mimetype="application/vnd.oasis.opendocument.presentation">
<office:automatic-styles>
<style:page-layout style:name="PM"><style:page-layout-properties fo:page-width="280mm" fo:page-height="157.5mm" style:print-orientation="landscape"/></style:page-layout>
<style:page-layout style:name="NM"><style:page-layout-properties fo:page-width="210mm" fo:page-height="297mm" style:print-orientation="portrait"/></style:page-layout>
</office:automatic-styles>
<office:master-styles><style:master-page style:name="Default" style:page-layout-name="PM"/></office:master-styles>
<office:body><office:presentation>
<draw:page draw:name="First" draw:master-page-name="Default">
<office:forms><form:form form:name="F"><form:text form:name="field" form:id="c1" xml:id="c1" form:current-value="Ada"/></form:form></office:forms>
<draw:frame svg:x="20mm" svg:y="20mm" svg:width="100mm" svg:height="20mm"><draw:text-box><text:p><text:a xlink:href="#Second">LINK</text:a></text:p></draw:text-box></draw:frame>
<draw:control draw:control="c1" svg:x="20mm" svg:y="60mm" svg:width="60mm" svg:height="10mm"/>
<office:annotation svg:x="150mm" svg:y="20mm"><dc:creator>Ada</dc:creator><text:p>note</text:p></office:annotation>
<presentation:notes style:page-layout-name="NM"><draw:frame presentation:class="notes" svg:x="20mm" svg:y="150mm" svg:width="170mm" svg:height="100mm"><draw:text-box><text:p>SPEAKER</text:p></draw:text-box></draw:frame></presentation:notes>
</draw:page>
<draw:page draw:name="Second" draw:master-page-name="Default">
<draw:frame svg:x="20mm" svg:y="20mm" svg:width="100mm" svg:height="20mm"><draw:text-box><text:p>TWO</text:p></draw:text-box></draw:frame>
</draw:page>
</office:presentation></office:body>
</office:document>`)
}

// TestPaper_Slides pins that a slide shrinks to its paper, centered, with its
// text and its annotations, that it does not grow, and that it stays valid
// PDF/A.
func TestPaper_Slides(t *testing.T) {
	input := slides(t)
	width, height := points(28000), points(15750)

	opts := lok.DefaultOptions()
	opts.ExportNotes = true
	plain := convertFixture(t, input, opts)
	plainText := pageText(t, plain, 1)[0]
	plainAnnotations := annotations(t, plain)

	if len(plainAnnotations) < 3 {
		t.Fatalf("%d annotations, want a link, a field and a comment", len(plainAnnotations))
	}

	tests := []struct {
		name      string
		paper     lok.PaperFormat
		landscape bool
		keep      bool
		size      string
		pdfa      models.PDFAProfile
	}{
		{"A5 in the slide's orientation", lok.PaperFormatA5, false, true, "595x420", ""},
		{"A5 portrait", lok.PaperFormatA5, false, false, "420x595", ""},
		{"A3 landscape", lok.PaperFormatA3, true, false, "1191x842", ""},
		{"PDF/A", lok.PaperFormatA5, false, true, "595x420", models.PDFA2b},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := opts
			opts.PaperFormat, opts.Landscape, opts.KeepPageOrientation = tt.paper, tt.landscape, tt.keep
			if tt.pdfa != "" {
				opts.PDFVersion, opts.ExportFormFields, opts.ExportNotes = 2, false, false
			}

			out := convertFixture(t, input, opts)
			if got := pageSizes(t, out); !slices.Equal(got, []string{tt.size, tt.size}) {
				t.Fatalf("pages %v, want two of %s", got, tt.size)
			}

			paperWidth, paperHeight := pdfPageSize(t, out)
			scale := min(1, paperWidth/width, paperHeight/height)
			across := func(x float64) float64 { return x*scale + (paperWidth-width*scale)/2 }
			up := func(y float64) float64 { return y*scale + (paperHeight-height*scale)/2 }

			if text := pageText(t, out, 1)[0]; !approxEqual(text.X, across(plainText.X), tolerance) || !approxEqual(text.Y, up(plainText.Y), tolerance) {
				t.Errorf("the text is at %.1f, %.1f, want %.1f, %.1f", text.X, text.Y, across(plainText.X), up(plainText.Y))
			}

			if tt.pdfa != "" {
				assertPDFACompliant(t, out, tt.pdfa)
				return
			}

			got := annotations(t, out)
			if len(got) != len(plainAnnotations) {
				t.Fatalf("%d annotations, want %d", len(got), len(plainAnnotations))
			}

			for i, a := range got {
				before := plainAnnotations[i]
				want := []float64{across(before.Rect[0]), up(before.Rect[1]), across(before.Rect[2]), up(before.Rect[3])}
				if !slices.EqualFunc(a.Rect[:], want, func(a, b float64) bool { return approxEqual(a, b, tolerance) }) {
					t.Errorf("the %s is at %v, want %v", a.Subtype, a.Rect, want)
				}

				if a.DestPage != before.DestPage {
					t.Errorf("the %s leads to page %d, want %d", a.Subtype, a.DestPage, before.DestPage)
				}
			}
		})
	}
}

// annotations returns the annotations of the first page.
func annotations(t *testing.T, path string) []models.Annotation {
	t.Helper()

	found, err := openPDF(t, path).ExtractAnnotations(context.Background(), 1)
	if err != nil {
		t.Fatalf("reading the annotations of %q: %v", path, err)
	}

	return found
}

// TestExportOnlyNotesPages pins that the notes pages export without the slides,
// with or without [lok.Options.ExportNotesPages].
func TestExportOnlyNotesPages(t *testing.T) {
	input := slides(t)

	for _, both := range []bool{false, true} {
		opts := lok.DefaultOptions()
		opts.ExportOnlyNotesPages, opts.ExportNotesPages = true, both

		out := convertFixture(t, input, opts)
		if width, height := pdfPageSize(t, out); width > height || !strings.Contains(pdfText(t, out), "SPEAKER") {
			t.Errorf("ExportNotesPages %t: a page of %.0f x %.0f, want the notes page", both, width, height)
		}
	}
}

// TestCLI_Paper pins the flag that keeps the orientation of the pages.
func TestCLI_Paper(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out.pdf")

	runCLI(t, "--input-path", slides(t), "--output-path", out, "--paper-format", "2", "--keep-page-orientation")

	if got := pageSizes(t, out); !slices.Equal(got, []string{"595x420", "595x420"}) {
		t.Errorf("pages %v, want two of 595x420", got)
	}
}
