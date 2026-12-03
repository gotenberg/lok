//go:build integration

package integration

import (
	"archive/zip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/lok/pkg/lok"
)

const odfNamespaces = `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0"
 xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"
 xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"
 xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"
 xmlns:presentation="urn:oasis:names:tc:opendocument:xmlns:presentation:1.0"
 xmlns:fo="urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0"
 xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0"
 office:version="1.3"`

// fontFaces declares one font face per family, named after the family.
func fontFaces(families ...string) string {
	var b strings.Builder
	b.WriteString("<office:font-face-decls>")
	for _, f := range families {
		b.WriteString(`<style:font-face style:name="` + f + `" svg:font-family="'` + f + `'"/>`)
	}
	b.WriteString("</office:font-face-decls>")

	return b.String()
}

func writeFixture(t *testing.T, name, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// missingFontsWriter writes a forty-page Writer document using a missing font
// on the first page, on the last page and in the header.
func missingFontsWriter(t *testing.T) string {
	t.Helper()

	var pages strings.Builder
	for i := 2; i < 40; i++ {
		pages.WriteString(`<text:p text:style-name="Break">filler</text:p>`)
	}

	return writeFixture(t, "fonts.fodt", `<?xml version="1.0" encoding="UTF-8"?>
<office:document `+odfNamespaces+` office:mimetype="application/vnd.oasis.opendocument.text">
`+fontFaces("Lok Missing First Page", "Lok Missing Last Page", "Lok Missing Header")+`
<office:styles>
 <style:style style:name="Standard" style:family="paragraph"/>
 <style:style style:name="Header" style:family="paragraph"><style:text-properties style:font-name="Lok Missing Header"/></style:style>
</office:styles>
<office:automatic-styles>
 <style:style style:name="First" style:family="paragraph"><style:text-properties style:font-name="Lok Missing First Page"/></style:style>
 <style:style style:name="Break" style:family="paragraph"><style:paragraph-properties fo:break-before="page"/></style:style>
 <style:style style:name="Last" style:family="paragraph"><style:paragraph-properties fo:break-before="page"/><style:text-properties style:font-name="Lok Missing Last Page"/></style:style>
 <style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm"/><style:header-style/></style:page-layout>
</office:automatic-styles>
<office:master-styles>
 <style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header><text:p text:style-name="Header">header</text:p></style:header></style:master-page>
</office:master-styles>
<office:body><office:text>
 <text:p text:style-name="First">first</text:p>
 `+pages.String()+`
 <text:p text:style-name="Last">last</text:p>
</office:text></office:body>
</office:document>`)
}

// missingFontsCalc writes a two-sheet Calc document using a missing font in
// the first cell, in row 2000 and on the second sheet.
func missingFontsCalc(t *testing.T) string {
	t.Helper()

	cell := func(style, text string) string {
		return `<table:table-cell table:style-name="` + style + `" office:value-type="string"><text:p>` + text + `</text:p></table:table-cell>`
	}

	return writeFixture(t, "fonts.fods", `<?xml version="1.0" encoding="UTF-8"?>
<office:document `+odfNamespaces+` office:mimetype="application/vnd.oasis.opendocument.spreadsheet">
`+fontFaces("Lok Missing First Cell", "Lok Missing Far Row", "Lok Missing Second Sheet")+`
<office:styles><style:style style:name="Default" style:family="table-cell"/></office:styles>
<office:automatic-styles>
 <style:style style:name="first" style:family="table-cell" style:parent-style-name="Default"><style:text-properties style:font-name="Lok Missing First Cell"/></style:style>
 <style:style style:name="far" style:family="table-cell" style:parent-style-name="Default"><style:text-properties style:font-name="Lok Missing Far Row"/></style:style>
 <style:style style:name="second" style:family="table-cell" style:parent-style-name="Default"><style:text-properties style:font-name="Lok Missing Second Sheet"/></style:style>
</office:automatic-styles>
<office:body><office:spreadsheet>
 <table:table table:name="One">
  <table:table-column/>
  <table:table-row>`+cell("first", "first")+`</table:table-row>
  <table:table-row table:number-rows-repeated="1998"><table:table-cell/></table:table-row>
  <table:table-row>`+cell("far", "far")+`</table:table-row>
 </table:table>
 <table:table table:name="Two">
  <table:table-column/>
  <table:table-row>`+cell("second", "second")+`</table:table-row>
 </table:table>
</office:spreadsheet></office:body>
</office:document>`)
}

// missingFontsImpress writes a ten-slide Impress document using a missing
// font on the first and the last slide.
func missingFontsImpress(t *testing.T) string {
	t.Helper()

	slide := func(name, style, text string) string {
		return `<draw:page draw:name="` + name + `" draw:master-page-name="Default"><draw:frame svg:x="2cm" svg:y="2cm" svg:width="20cm" svg:height="3cm"><draw:text-box><text:p><text:span text:style-name="` + style + `">` + text + `</text:span></text:p></draw:text-box></draw:frame></draw:page>`
	}

	var slides strings.Builder
	slides.WriteString(slide("s1", "first", "first"))
	for i := 2; i < 10; i++ {
		slides.WriteString(`<draw:page draw:name="filler` + string(rune('0'+i)) + `" draw:master-page-name="Default"/>`)
	}
	slides.WriteString(slide("s10", "last", "last"))

	return writeFixture(t, "fonts.fodp", `<?xml version="1.0" encoding="UTF-8"?>
<office:document `+odfNamespaces+` office:mimetype="application/vnd.oasis.opendocument.presentation">
`+fontFaces("Lok Missing First Slide", "Lok Missing Last Slide")+`
<office:styles/>
<office:automatic-styles>
 <style:page-layout style:name="PM1"><style:page-layout-properties fo:page-width="28cm" fo:page-height="15.75cm"/></style:page-layout>
 <style:style style:name="first" style:family="text"><style:text-properties style:font-name="Lok Missing First Slide"/></style:style>
 <style:style style:name="last" style:family="text"><style:text-properties style:font-name="Lok Missing Last Slide"/></style:style>
</office:automatic-styles>
<office:master-styles><style:master-page style:name="Default" style:page-layout-name="PM1"/></office:master-styles>
<office:body><office:presentation>`+slides.String()+`</office:presentation></office:body>
</office:document>`)
}

// missingFontsDocx writes a forty-page DOCX using a missing font on the first
// and the last page.
func missingFontsDocx(t *testing.T) string {
	t.Helper()

	run := func(font, text string) string {
		return `<w:r><w:rPr><w:rFonts w:ascii="` + font + `" w:hAnsi="` + font + `"/></w:rPr><w:t>` + text + `</w:t></w:r>`
	}

	var body strings.Builder
	body.WriteString(`<w:p>` + run("Lok Missing Docx First", "first") + `</w:p>`)
	for i := 1; i < 40; i++ {
		body.WriteString(`<w:p><w:r><w:br w:type="page"/><w:t>filler</w:t></w:r></w:p>`)
	}
	body.WriteString(`<w:p>` + run("Lok Missing Docx Last", "last") + `</w:p>`)

	path := filepath.Join(t.TempDir(), "fonts.docx")

	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)

	for _, e := range []struct{ name, body string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
 <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
 <Default Extension="xml" ContentType="application/xml"/>
 <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
</Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
 <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`},
		{"word/document.xml", `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body.String() + `</w:body></w:document>`},
	} {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	return path
}

// installedFontsWriter writes a Writer document drawn only with installed
// fonts, one of them asked for text it has no glyphs for.
func installedFontsWriter(t *testing.T) string {
	t.Helper()

	return writeFixture(t, "installed.fodt", `<?xml version="1.0" encoding="UTF-8"?>
<office:document `+odfNamespaces+` office:mimetype="application/vnd.oasis.opendocument.text">
`+fontFaces("Liberation Serif", "Liberation Sans")+`
<office:styles><style:style style:name="Standard" style:family="paragraph"/></office:styles>
<office:automatic-styles>
 <style:style style:name="Serif" style:family="paragraph"><style:text-properties style:font-name="Liberation Serif"/></style:style>
 <style:style style:name="Sans" style:family="paragraph"><style:text-properties style:font-name="Liberation Sans"/></style:style>
</office:automatic-styles>
<office:body><office:text>
 <text:p text:style-name="Serif">serif</text:p>
 <text:p text:style-name="Serif">漢字</text:p>
 <text:p text:style-name="Sans">sans</text:p>
</office:text></office:body>
</office:document>`)
}

func TestConvert_FontsMissing(t *testing.T) {
	pageOne := lok.DefaultOptions()
	pageOne.PageRanges = "1"

	cases := []struct {
		name  string
		input func(*testing.T) string
		opts  lok.Options
		want  []string
	}{
		{
			name:  "writer first page, last page and header",
			input: missingFontsWriter,
			opts:  lok.DefaultOptions(),
			want:  []string{"Lok Missing First Page", "Lok Missing Header", "Lok Missing Last Page"},
		},
		{
			name:  "writer page range leaves out the pages not exported",
			input: missingFontsWriter,
			opts:  pageOne,
			want:  []string{"Lok Missing First Page", "Lok Missing Header"},
		},
		{
			name:  "calc first cell, far row and second sheet",
			input: missingFontsCalc,
			opts:  lok.DefaultOptions(),
			want:  []string{"Lok Missing Far Row", "Lok Missing First Cell", "Lok Missing Second Sheet"},
		},
		{
			name:  "impress first and last slide",
			input: missingFontsImpress,
			opts:  lok.DefaultOptions(),
			want:  []string{"Lok Missing First Slide", "Lok Missing Last Slide"},
		},
		{
			name:  "docx first and last page",
			input: missingFontsDocx,
			opts:  lok.DefaultOptions(),
			want:  []string{"Lok Missing Docx First", "Lok Missing Docx Last"},
		},
		{
			name:  "installed fonts, with glyph fallback",
			input: installedFontsWriter,
			opts:  lok.DefaultOptions(),
			want:  nil,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			input := c.input(t)

			// Converting twice checks that no cache in the long-lived office
			// hides a replacement from the second conversion.
			for range 2 {
				report, err := lok.Convert(sharedOffice, input, filepath.Join(t.TempDir(), "out.pdf"), c.opts)
				if err != nil {
					t.Fatalf("Convert failed: %v", err)
				}

				// The test image lacks Carlito, so a document's default
				// Calibri may show up: only the fixture's fonts matter.
				got := slices.DeleteFunc(report.FontsMissing, func(f string) bool { return f == "Calibri" })
				if !slices.Equal(got, c.want) {
					t.Fatalf("FontsMissing = %q, want %q", got, c.want)
				}
			}
		})
	}
}

func TestCLI_LongRunningFontsMissing(t *testing.T) {
	dir := t.TempDir()

	cmd := exec.Command(cliBinary(t), "--long-running")
	cmd.Stdin = strings.NewReader(`{"inputPath":"` + missingFontsCalc(t) + `","outputPath":"` + filepath.Join(dir, "out.pdf") + `"}` + "\n")

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("lok --long-running failed: %v: %s", err, out)
	}

	var resp longRunningResponse
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatalf("response %q is not JSON: %v", out, err)
	}

	want := []string{"Lok Missing Far Row", "Lok Missing First Cell", "Lok Missing Second Sheet"}
	if !resp.Success || !slices.Equal(resp.FontsMissing, want) {
		t.Fatalf("response = %+v, want success with fontsMissing %q", resp, want)
	}
}
