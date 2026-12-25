//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"

	"github.com/gotenberg/lok/pkg/lok"
)

// workbook writes a flat ODS of six sheets: One, Secret, which is hidden, Empty,
// Total, which adds up the numbers of Secret, Printed, which is hidden and has a
// print range, and Last. The first one links to Total.
func workbook(t *testing.T, attributes string) string {
	t.Helper()

	table := func(name, style, attributes, cells string) string {
		return `<table:table table:name="` + name + `" table:style-name="` + style + `" ` + attributes + `><table:table-row>` + cells + `</table:table-row></table:table>`
	}
	text := func(s string) string {
		return `<table:table-cell office:value-type="string"><text:p>` + s + `</text:p></table:table-cell>`
	}

	return writeFixture(t, "workbook.fods", `<?xml version="1.0" encoding="UTF-8"?>
<office:document `+odfNamespaces+` xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:of="urn:oasis:names:tc:opendocument:xmlns:of:1.2" office:mimetype="application/vnd.oasis.opendocument.spreadsheet">
<office:automatic-styles>
<style:style style:name="V" style:family="table"><style:table-properties table:display="true"/></style:style>
<style:style style:name="H" style:family="table"><style:table-properties table:display="false"/></style:style>
</office:automatic-styles>
<office:body><office:spreadsheet `+attributes+`>`+
		table("One", "V", "", text(`<text:a xlink:href="#Total.A1">cell-one</text:a>`))+
		table("Secret", "H", "", `<table:table-cell office:value-type="float" office:value="40"><text:p>40</text:p></table:table-cell><table:table-cell office:value-type="float" office:value="2"><text:p>2</text:p></table:table-cell>`+text("cell-secret"))+
		table("Empty", "V", "", `<table:table-cell/>`)+
		table("Total", "V", "", `<table:table-cell table:formula="of:=SUM([$Secret.A1:.B1])+1000" office:value-type="float" office:value="0"><text:p>0</text:p></table:table-cell>`)+
		table("Printed", "H", `table:print-ranges="Printed.A1:Printed.A1"`, text("cell-printed"))+
		table("Last", "V", "", text("cell-last"))+`
</office:spreadsheet></office:body>
</office:document>`)
}

// sheetCells returns what the cells of [workbook] print, in order.
func sheetCells(t *testing.T, path string) []string {
	t.Helper()

	var cells []string
	for word := range strings.FieldsSeq(pdfText(t, path)) {
		if strings.HasPrefix(word, "cell-") || word == "1042" {
			cells = append(cells, word)
		}
	}

	return cells
}

// TestSheets pins the sheets a workbook prints on ordinary and on single pages,
// that a formula reads a sheet that is left out, and that the protection of the
// workbook changes nothing.
func TestSheets(t *testing.T) {
	tests := []struct {
		name    string
		options func(*lok.Options)
		want    []string
	}{
		{"visible", func(*lok.Options) {}, []string{"cell-one", "1042", "cell-last"}},
		{"every sheet", func(o *lok.Options) { o.ExportHiddenSheets = true }, []string{"cell-one", "cell-secret", "1042", "cell-printed", "cell-last"}},
		{"names", func(o *lok.Options) { o.Sheets = []string{"Last", "Total"} }, []string{"1042", "cell-last"}},
		{"hidden name", func(o *lok.Options) { o.Sheets = []string{"Secret"} }, []string{"cell-secret"}},
		{"numbers", func(o *lok.Options) { o.SheetNumbers = []int{1, 5} }, []string{"cell-one", "cell-printed"}},
	}

	for _, attributes := range []string{"", `table:structure-protected="true"`} {
		input := workbook(t, attributes)

		for _, single := range []bool{false, true} {
			for _, tt := range tests {
				t.Run(fmt.Sprintf("%s/single %t/%s", tt.name, single, attributes), func(t *testing.T) {
					opts := lok.DefaultOptions()
					opts.SinglePageSheets = single
					tt.options(&opts)

					out := convertFixture(t, input, opts)
					if got := sheetCells(t, out); !slices.Equal(got, tt.want) {
						t.Errorf("cells %v, want %v", got, tt.want)
					}

					// The empty sheet has no page of its own either.
					if got := pdfPageCount(t, out); got != len(tt.want) {
						t.Errorf("%d pages, want %d", got, len(tt.want))
					}
				})
			}
		}
	}
}

// TestSheets_LeftOut pins that nothing of a sheet that is left out remains on
// single pages, bookmark included, and that the PDF is valid and tagged.
func TestSheets_LeftOut(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.SinglePageSheets = true
	opts.PDFVersion = 2
	opts.TaggedPdf = true
	opts.MarginTop, opts.MarginRight, opts.MarginBottom, opts.MarginLeft = new(500), new(500), new(500), new(500)

	out := convertFixture(t, workbook(t, ""), opts)
	assertPDFACompliant(t, out, models.PDFA2b)

	if !pdfTagged(t, out) {
		t.Error("the PDF has no tags")
	}

	outline, err := openPDF(t, out).Bookmarks(context.Background())
	if err != nil {
		t.Fatalf("reading the bookmarks: %v", err)
	}

	var got []string
	for _, b := range outline {
		got = append(got, fmt.Sprintf("%s on %d", b.Title, b.PageNumber))
	}

	if want := []string{"One on 1", "Total on 2", "Last on 3"}; !slices.Equal(got, want) {
		t.Errorf("bookmarks %q, want %q", got, want)
	}
}

// TestSheets_Empty pins the page that stands for sheets without content: one
// blank page of the paper.
func TestSheets_Empty(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.SinglePageSheets = true
	opts.Sheets = []string{"Empty"}
	opts.PaperFormat = lok.PaperFormatA5

	out := convertFixture(t, workbook(t, ""), opts)
	if got := pageSizes(t, out); !slices.Equal(got, []string{"420x595"}) {
		t.Errorf("pages %v, want one of 420x595", got)
	}

	if text := strings.TrimSpace(pdfText(t, out)); text != "" {
		t.Errorf("the page holds %q", text)
	}
}

func TestSheets_Unknown(t *testing.T) {
	input := workbook(t, "")

	for want, options := range map[string]func(*lok.Options){
		`the workbook has no sheet named "last"`:   func(o *lok.Options) { o.Sheets = []string{"One", "last"} },
		`the workbook has no sheet 7: it has 6`:    func(o *lok.Options) { o.SheetNumbers = []int{7} },
		`the workbook has no sheet named "\ncell"`: func(o *lok.Options) { o.Sheets = []string{"\ncell"} },
	} {
		opts := lok.DefaultOptions()
		options(&opts)

		_, err := lok.Convert(sharedOffice, input, filepath.Join(t.TempDir(), "out.pdf"), opts)
		if !errors.Is(err, lok.ErrUnknownSheet) || !strings.Contains(err.Error(), want) {
			t.Errorf("Convert err = %v, want %s", err, want)
		}
	}
}

// TestCLI_Sheets pins the flags that select sheets, and the fields and the
// failure code of a long-running request.
func TestCLI_Sheets(t *testing.T) {
	dir := t.TempDir()
	input := workbook(t, "")

	out := filepath.Join(dir, "flags.pdf")
	runCLI(t, "--input-path", input, "--output-path", out, "--sheet", "Last", "--sheet", "One", "--sheet-number", "2")

	if got, want := sheetCells(t, out), []string{"cell-one", "cell-secret", "cell-last"}; !slices.Equal(got, want) {
		t.Errorf("cells %v, want %v", got, want)
	}

	var requests strings.Builder
	for i, fields := range []string{`"sheets":["Last"]`, `"sheetNumbers":[2]`, `"exportHiddenSheets":true`, `"sheets":["Nope"]`, `"pageRanges":""`} {
		fmt.Fprintf(&requests, `{"inputPath":%q,"outputPath":%q,%s}`+"\n", input, filepath.Join(dir, fmt.Sprintf("%d.pdf", i)), fields)
	}

	cmd := exec.Command(cliBinary(t), "--long-running")
	cmd.Stdin = strings.NewReader(requests.String())

	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("lok --long-running failed: %v: %s", err, output)
	}

	var codes []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(output)), "\n") {
		var resp longRunningResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("response %q is not JSON: %v", line, err)
		}

		codes = append(codes, resp.Code)
	}

	if want := []string{"", "", "", "unknown_sheet", ""}; !slices.Equal(codes, want) {
		t.Fatalf("codes = %q, want %q", codes, want)
	}

	for i, want := range map[int][]string{0: {"cell-last"}, 1: {"cell-secret"}, 2: {"cell-one", "cell-secret", "1042", "cell-printed", "cell-last"}, 4: {"cell-one", "1042", "cell-last"}} {
		if got := sheetCells(t, filepath.Join(dir, fmt.Sprintf("%d.pdf", i))); !slices.Equal(got, want) {
			t.Errorf("request %d: cells %v, want %v", i, got, want)
		}
	}
}

// runCLI runs lok once and fails the test when it does.
func runCLI(t *testing.T, args ...string) {
	t.Helper()

	if output, err := exec.Command(cliBinary(t), args...).CombinedOutput(); err != nil {
		t.Fatalf("lok %v failed: %v: %s", args, err, output)
	}
}
