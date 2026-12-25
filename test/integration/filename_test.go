//go:build integration

package integration

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/lok/pkg/lok"
)

// fileFieldsDocument writes a document with fields that show the folder or the
// name of its file, in every place of its format where LibreOffice prints them.
func fileFieldsDocument(t *testing.T, ext string) string {
	t.Helper()

	fields := func(place string) string {
		field := func(display string) string {
			return `<text:file-name text:display="` + display + `">author</text:file-name>`
		}

		return `<text:p>` + place + `-full ` + field("full") + `|</text:p>` +
			`<text:p>` + place + `-folder ` + field("path") + `|</text:p>` +
			`<text:p>` + place + `-line <text:span>` + field("full") + `</text:span>+` + field("path") + `+` + field("name-and-extension") + `+` + field("full") + `|</text:p>`
	}
	frame := func(place, attributes string) string {
		return `<draw:frame ` + attributes + ` svg:x="1cm" svg:width="25cm" svg:height="3cm"><draw:text-box>` + fields(place) + `</draw:text-box></draw:frame>`
	}

	// A form control has the interface of a text, and no text.
	form := `<office:forms><form:form form:name="Form"><form:text form:name="Control" xml:id="control" form:id="control"/></form:form></office:forms>`
	control := func(attributes string) string {
		return `<draw:control ` + attributes + ` draw:control="control" svg:x="20cm" svg:width="3cm" svg:height="1cm"/>`
	}
	table := func(place string) string {
		return `<table:table><table:table-column/><table:table-row><table:table-cell>` + fields(place) + `</table:table-cell></table:table-row></table:table>`
	}
	drawing := `<draw:page draw:name="One" draw:master-page-name="D">` + form + control(`draw:layer="controls" svg:y="1cm"`) + frame("shape", `draw:layer="layout" svg:y="1cm"`) +
		`<draw:g>` + frame("group", `draw:layer="layout" svg:y="5cm"`) + `</draw:g>` +
		`<draw:frame svg:x="1cm" svg:y="10cm" svg:width="25cm" svg:height="3cm">` + table("table") + `</draw:frame></draw:page>`

	document := map[string]struct{ format, kind, master, body string }{
		"fodt": {
			"text", "text",
			`<style:header>` + fields("header") + `</style:header><style:footer>` + fields("footer") + `</style:footer>`,
			form + fields("body") + `<text:p>` + control(`text:anchor-type="paragraph" svg:y="1cm"`) + `</text:p><text:p>` + frame("frame", `text:anchor-type="paragraph" svg:y="1cm"`) + `</text:p>` +
				`<text:p><draw:frame text:anchor-type="paragraph" svg:x="1cm" svg:y="6cm" svg:width="25cm" svg:height="3cm"><draw:text-box>` + table("floating") + `</draw:text-box></draw:frame></text:p>` +
				`<text:p>fixed <text:file-name text:display="full" text:fixed="true">/author/a.odt</text:file-name>|</text:p>`,
		},
		"fods": {
			"spreadsheet", "spreadsheet",
			`<style:header><style:region-center>` + fields("center") + `</style:region-center><style:region-right>` + fields("right") + `</style:region-right></style:header><style:footer>` + fields("footer") + `</style:footer>`,
			`<table:table table:name="One"><table:table-row><table:table-cell office:value-type="string"><text:p>cell</text:p></table:table-cell></table:table-row></table:table>`,
		},
		"fodp": {"presentation", "presentation", frame("master", `draw:layer="backgroundobjects" svg:y="15cm"`), drawing},
		"fodg": {"graphics", "drawing", frame("master", `draw:layer="backgroundobjects" svg:y="15cm"`), drawing},
	}[ext]

	masterPage := map[string]string{"fodt": "Standard", "fods": "Default"}[ext]
	if masterPage == "" {
		masterPage = "D"
	}

	return writeFixture(t, "My report."+ext, `<?xml version="1.0" encoding="UTF-8"?>
<office:document `+odfNamespaces+` xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0" office:mimetype="application/vnd.oasis.opendocument.`+document.format+`">
<office:styles/>
<office:automatic-styles><style:page-layout style:name="PL"><style:page-layout-properties fo:page-width="29cm" fo:page-height="21cm" fo:margin-top="1cm" fo:margin-right="1cm" fo:margin-bottom="1cm" fo:margin-left="1cm"/><style:header-style><style:header-footer-properties fo:min-height="1cm"/></style:header-style><style:footer-style><style:header-footer-properties fo:min-height="1cm"/></style:footer-style></style:page-layout></office:automatic-styles>
<office:master-styles><style:master-page style:name="`+masterPage+`" style:page-layout-name="PL">`+document.master+`</style:master-page></office:master-styles>
<office:body><office:`+document.kind+`>`+document.body+`</office:`+document.kind+`></office:body>
</office:document>`)
}

// TestHideDocumentFolder pins that a field prints the folder of the document by
// default, and that the option leaves its name alone, wherever the field is.
func TestHideDocumentFolder(t *testing.T) {
	places := map[string][]string{
		"fodt": {"header", "body", "frame", "floating", "footer"},
		"fods": {"center", "right", "footer"},
		"fodp": {"shape", "group", "table", "master"},
		"fodg": {"shape", "group", "table", "master"},
	}

	for ext, places := range places {
		for _, hide := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, hidden %t", ext, hide), func(t *testing.T) {
				opts := lok.DefaultOptions()
				opts.HideDocumentFolder = hide

				input := fileFieldsDocument(t, ext)
				text := strings.Join(strings.Fields(pdfText(t, convertFixture(t, input, opts))), "")

				if got := strings.Contains(text, strings.ReplaceAll(filepath.Dir(input), " ", "")); got == hide {
					t.Errorf("the PDF text holds the folder: %t, want %t:\n%s", got, !hide, text)
				}

				if ext == "fodt" && !strings.Contains(text, "fixed/author/a.odt|") {
					t.Errorf("the PDF text lacks the fixed field:\n%s", text)
				}

				if !hide {
					return
				}

				name := "Myreport." + ext
				for _, place := range places {
					for _, want := range []string{place + "-full" + name + "|", place + "-folder|", place + "-line" + name + "++" + name + "+" + name + "|"} {
						if !strings.Contains(text, want) {
							t.Errorf("the PDF text lacks %q:\n%s", want, text)
						}
					}
				}
			})
		}
	}
}

// TestConvert_FileNames pins that a name with a character that means something
// in a URL opens, prints as it is, and names the PDF.
func TestConvert_FileNames(t *testing.T) {
	for _, name := range []string{"a#b", "50%", "a%20b", "a?b", "a&b;c=d", "a [1]"} {
		t.Run(name, func(t *testing.T) {
			input := writeFixture(t, name+".csv", "cell\n")

			output := filepath.Join(t.TempDir(), name+".pdf")
			if _, err := lok.Convert(sharedOffice, input, output, lok.DefaultOptions()); err != nil {
				t.Fatalf("Convert failed: %v", err)
			}

			// The only sheet of a CSV has the name of the file.
			if text := strings.Fields(pdfText(t, output)); !slices.Contains(text, "cell") || !strings.Contains(strings.Join(text, " "), name) {
				t.Errorf("the PDF text is %q, want the cell and %q", text, name)
			}
		})
	}
}
